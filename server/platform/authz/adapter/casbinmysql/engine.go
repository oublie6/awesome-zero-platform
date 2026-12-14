package casbinmysql

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/casbin/casbin/v2"
	"github.com/casbin/casbin/v2/model"
	foundationdb "github.com/oublie6/awesome-zero-platform/server/foundation/database"
	"github.com/oublie6/awesome-zero-platform/server/platform/authz"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const modelText = `[request_definition]
r = sub, obj, act

[policy_definition]
p = sub, obj, act

[role_definition]
g = _, _

[policy_effect]
e = some(where (p.eft == allow))

[matchers]
m = g(r.sub, p.sub) && keyMatch2(r.obj, p.obj) && regexMatch(r.act, p.act)
`

type Engine struct {
	enforcer *casbin.SyncedEnforcer
	db       *sql.DB
	sqlConn  sqlx.SqlConn

	adminMu sync.Mutex

	stateMu          sync.RWMutex
	loadedAt         time.Time
	localVersion     uint64
	databaseVersion  uint64
	lastSyncAt       time.Time
	lastSyncErr      error
	watcherConnected bool

	clusterEnabled bool
	cluster        ClusterConfig
	redis          *redis.Client
	lifecycleMu    sync.Mutex
	cancel         context.CancelFunc
	wg             sync.WaitGroup
}

func New(db *sql.DB) (*Engine, error) {
	if db == nil {
		return nil, fmt.Errorf("mysql database is required")
	}
	cfg := ClusterConfig{}
	cfg.prepare()
	e := &Engine{
		db: db, sqlConn: foundationdb.WrapSqlConn(db), cluster: cfg,
	}
	if err := e.reloadStablePolicy(context.Background(), 0); err != nil {
		return nil, err
	}
	return e, nil
}

func (e *Engine) Enforce(_ context.Context, subject, resource, action string) (bool, error) {
	active, err := e.activeEnforcer()
	if err != nil {
		return false, err
	}
	return active.Enforce(authz.NormalizePrincipal(subject), resource, action)
}

func (e *Engine) AddRoleForUser(ctx context.Context, accountID, role string) (bool, error) {
	accountID = authz.NormalizePrincipal(accountID)
	role = strings.TrimSpace(role)
	return e.mutateRules(ctx, func(rules []authz.RawRule) ([]authz.RawRule, error) {
		return addRule(rules, authz.RawRule{PType: "g", Values: []string{accountID, role}}), nil
	})
}

func (e *Engine) DeleteRoleForUser(ctx context.Context, accountID, role string) (bool, error) {
	accountID = authz.NormalizePrincipal(accountID)
	role = strings.TrimSpace(role)
	return e.mutateRules(ctx, func(rules []authz.RawRule) ([]authz.RawRule, error) {
		return removeExactRule(rules, authz.RawRule{PType: "g", Values: []string{accountID, role}}), nil
	})
}

func (e *Engine) AddPermissionForRole(ctx context.Context, role, resource, action string) (bool, error) {
	role = strings.TrimSpace(role)
	resource = strings.TrimSpace(resource)
	action = strings.TrimSpace(action)
	return e.mutateRules(ctx, func(rules []authz.RawRule) ([]authz.RawRule, error) {
		return addRule(rules, authz.RawRule{PType: "p", Values: []string{role, resource, action}}), nil
	})
}

func (e *Engine) DeletePermissionForRole(ctx context.Context, role, resource, action string) (bool, error) {
	role = strings.TrimSpace(role)
	resource = strings.TrimSpace(resource)
	action = strings.TrimSpace(action)
	return e.mutateRules(ctx, func(rules []authz.RawRule) ([]authz.RawRule, error) {
		return removeExactRule(rules, authz.RawRule{PType: "p", Values: []string{role, resource, action}}), nil
	})
}

func (e *Engine) DeleteUser(ctx context.Context, accountID string) (bool, error) {
	accountID = authz.NormalizePrincipal(accountID)
	return e.mutateRules(ctx, func(rules []authz.RawRule) ([]authz.RawRule, error) {
		filtered := rules[:0]
		for _, rule := range rules {
			values := trimmedValues(rule.Values)
			if len(values) > 0 && values[0] == accountID && (rule.PType == "p" || rule.PType == "g") {
				continue
			}
			filtered = append(filtered, rule)
		}
		return filtered, nil
	})
}

func (e *Engine) DeleteRole(ctx context.Context, role string) (bool, error) {
	role = strings.TrimSpace(role)
	return e.mutateRules(ctx, func(rules []authz.RawRule) ([]authz.RawRule, error) {
		filtered := rules[:0]
		for _, rule := range rules {
			values := trimmedValues(rule.Values)
			if rule.PType == "p" && len(values) > 0 && values[0] == role {
				continue
			}
			if rule.PType == "g" && len(values) > 1 && (values[0] == role || values[1] == role) {
				continue
			}
			filtered = append(filtered, rule)
		}
		return filtered, nil
	})
}

func fingerprint(ptype string, values [6]string) (string, error) {
	payload, err := json.Marshal([7]string{ptype, values[0], values[1], values[2], values[3], values[4], values[5]})
	if err != nil {
		return "", fmt.Errorf("encode casbin rule fingerprint: %w", err)
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

func padded(rule []string) [6]string {
	var values [6]string
	copy(values[:], rule)
	return values
}

func addRule(rules []authz.RawRule, candidate authz.RawRule) []authz.RawRule {
	candidate = normalizeRawRules([]authz.RawRule{candidate})[0]
	for _, rule := range normalizeRawRules(rules) {
		if rule.PType == candidate.PType && strings.Join(rule.Values, "\x00") == strings.Join(candidate.Values, "\x00") {
			return rules
		}
	}
	return append(rules, candidate)
}

func removeExactRule(rules []authz.RawRule, candidate authz.RawRule) []authz.RawRule {
	candidate = normalizeRawRules([]authz.RawRule{candidate})[0]
	filtered := rules[:0]
	for _, rule := range rules {
		normalized := normalizeRawRules([]authz.RawRule{rule})[0]
		if normalized.PType == candidate.PType && strings.Join(normalized.Values, "\x00") == strings.Join(candidate.Values, "\x00") {
			continue
		}
		filtered = append(filtered, rule)
	}
	return filtered
}

func (e *Engine) setDatabaseVersion(version uint64) {
	e.stateMu.Lock()
	if version < e.databaseVersion {
		e.lastSyncErr = fmt.Errorf("authorization policy version regressed")
	} else {
		e.databaseVersion = version
	}
	e.stateMu.Unlock()
}

func (e *Engine) setSyncError(err error) {
	if err == nil {
		return
	}
	e.stateMu.Lock()
	e.lastSyncErr = err
	e.stateMu.Unlock()
}

func (e *Engine) setSyncSuccess(at time.Time) {
	e.stateMu.Lock()
	e.lastSyncErr = nil
	e.lastSyncAt = at.UTC()
	e.stateMu.Unlock()
}

func (e *Engine) setWatcherConnected(connected bool) {
	e.stateMu.Lock()
	e.watcherConnected = connected
	e.stateMu.Unlock()
}

func (e *Engine) syncSnapshot() (local, database uint64, syncErr error, lastSync time.Time, watcherConnected bool) {
	e.stateMu.RLock()
	defer e.stateMu.RUnlock()
	return e.localVersion, e.databaseVersion, e.lastSyncErr, e.lastSyncAt, e.watcherConnected
}

func (e *Engine) stateSnapshot() (loadedAt time.Time, local, database uint64, syncErr error, lastSync time.Time, watcherConnected bool) {
	e.stateMu.RLock()
	defer e.stateMu.RUnlock()
	return e.loadedAt, e.localVersion, e.databaseVersion, e.lastSyncErr, e.lastSyncAt, e.watcherConnected
}

// activeEnforcer captures one confirmed snapshot under the existing state lock.
// Published enforcers are never mutated. Known stale or failed state denies access.
func (e *Engine) activeEnforcer() (*casbin.SyncedEnforcer, error) {
	e.stateMu.RLock()
	defer e.stateMu.RUnlock()
	if e.enforcer == nil || e.lastSyncErr != nil || e.localVersion != e.databaseVersion {
		return nil, fmt.Errorf("authorization policy unavailable")
	}
	return e.enforcer, nil
}

func (e *Engine) publishSnapshot(candidate *casbin.SyncedEnforcer, version uint64) {
	e.stateMu.Lock()
	defer e.stateMu.Unlock()
	now := time.Now().UTC()
	e.enforcer = candidate
	e.localVersion = version
	e.databaseVersion = version
	e.loadedAt = now
	e.lastSyncAt = now
	e.lastSyncErr = nil
}

// Build an isolated Enforcer from the canonical logical rules in a database snapshot.
func (e *Engine) buildSnapshot(rules []authz.RawRule) (*casbin.SyncedEnforcer, error) {
	rules, err := canonicalStoredRules(rules)
	if err != nil {
		return nil, err
	}
	m, err := model.NewModelFromString(modelText)
	if err != nil {
		return nil, err
	}
	candidate, err := casbin.NewSyncedEnforcer(m)
	if err != nil {
		return nil, err
	}
	candidate.EnableAutoSave(false)
	for _, rule := range rules {
		values := stringSliceToAny(trimmedValues(rule.Values))
		if rule.PType == "p" {
			_, err = candidate.AddNamedPolicy("p", values...)
		} else {
			_, err = candidate.AddNamedGroupingPolicy("g", values...)
		}
		if err != nil {
			return nil, err
		}
	}
	return candidate, nil
}
