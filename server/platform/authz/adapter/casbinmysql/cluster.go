package casbinmysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"time"

	foundationdb "github.com/oublie6/awesome-zero-platform/server/foundation/database"
	"github.com/oublie6/awesome-zero-platform/server/platform/authz"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/logx"
)

const globalPolicyKey = "global"

type ClusterConfig struct {
	Enabled        bool
	InstanceID     string
	Channel        string
	PollInterval   time.Duration
	PublishTimeout time.Duration
	ReloadTimeout  time.Duration
}

type policyChangeMessage struct {
	Version   uint64    `json:"version"`
	Source    string    `json:"source"`
	ChangedAt time.Time `json:"changedAt"`
}

type policyQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func NewClustered(db *sql.DB, redisClient *redis.Client, cfg ClusterConfig) (*Engine, error) {
	engine, err := New(db)
	if err != nil {
		return nil, err
	}
	cfg.prepare()
	engine.cluster = cfg
	if !cfg.Enabled {
		return engine, nil
	}
	if redisClient == nil {
		return nil, fmt.Errorf("clustered authorization redis client is required")
	}
	engine.clusterEnabled = true
	engine.redis = redisClient
	return engine, nil
}

func (c *ClusterConfig) prepare() {
	c.InstanceID = strings.TrimSpace(c.InstanceID)
	if c.InstanceID == "" {
		c.InstanceID = strings.TrimSpace(os.Getenv("HOSTNAME"))
	}
	if c.InstanceID == "" {
		c.InstanceID = "app-api"
	}
	if strings.TrimSpace(c.Channel) == "" {
		c.Channel = "awesome-zero-platform:authz:policy-changed"
	}
	if c.PollInterval <= 0 {
		c.PollInterval = 20 * time.Second
	}
	if c.PublishTimeout <= 0 {
		c.PublishTimeout = 2 * time.Second
	}
	if c.ReloadTimeout <= 0 {
		c.ReloadTimeout = 5 * time.Second
	}
}

// Start verifies a loaded policy snapshot before publishing its version.
func (e *Engine) Start(ctx context.Context) error {
	if e == nil {
		return nil
	}
	e.lifecycleMu.Lock()
	defer e.lifecycleMu.Unlock()
	if e.cancel != nil {
		return fmt.Errorf("authorization policy synchronizer already started")
	}
	err := e.withPolicyLock(ctx, func(ctx context.Context) error {
		return e.reloadStablePolicy(ctx, 0)
	})
	if err != nil {
		return err
	}
	runCtx, cancel := context.WithCancel(ctx)
	e.cancel = cancel
	e.wg.Add(1)
	go e.pollPolicyVersion(runCtx)
	if e.clusterEnabled {
		e.wg.Add(1)
		go e.watchPolicyChanges(runCtx)
	}
	return nil
}

func (e *Engine) Close() error {
	if e == nil {
		return nil
	}
	e.lifecycleMu.Lock()
	defer e.lifecycleMu.Unlock()
	if e.cancel != nil {
		e.cancel()
		e.wg.Wait()
		e.cancel = nil
	}
	return nil
}

func (e *Engine) Name() string { return "authorization-policy" }

// Ping makes an out-of-date or failed policy synchronizer fail readiness while
// preserving the prior in-memory Enforcer until a reload succeeds.
func (e *Engine) Ping(ctx context.Context) error {
	if e == nil {
		return nil
	}
	err := e.withPolicyLock(ctx, e.pingLocked)
	if err != nil {
		e.setSyncError(err)
	}
	return err
}

func (e *Engine) pingLocked(ctx context.Context) error {
	version, err := e.currentPolicyVersion(ctx)
	if err != nil {
		e.setSyncError(err)
		return err
	}
	e.setDatabaseVersion(version)
	local, _, syncErr, lastSync, _ := e.syncSnapshot()
	if version != local || syncErr != nil || lastSync.IsZero() {
		err := fmt.Errorf("authorization policy is not synchronized: local=%d database=%d", local, version)
		e.setSyncError(err)
		return err
	}
	return nil
}

// Acquire the connection before adminMu on every database-backed policy
// operation. Otherwise a watcher can hold adminMu while waiting for the
// single connection already held by a coordinated writer.
func (e *Engine) withPolicyLock(ctx context.Context, fn func(context.Context) error) error {
	return foundationdb.WithConnection(ctx, e.db, func(ctx context.Context) error {
		e.adminMu.Lock()
		defer e.adminMu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		return fn(ctx)
	})
}

func (e *Engine) mutateRules(ctx context.Context, transform func([]authz.RawRule) ([]authz.RawRule, error)) (bool, error) {
	if transform == nil {
		return false, fmt.Errorf("authorization policy transform is required")
	}
	var changed bool
	err := e.withPolicyLock(ctx, func(ctx context.Context) error {
		var err error
		changed, err = e.mutateRulesLocked(ctx, transform)
		return err
	})
	return changed, err
}

func (e *Engine) mutateRulesLocked(ctx context.Context, transform func([]authz.RawRule) ([]authz.RawRule, error)) (bool, error) {
	var nextVersion uint64
	changed := false
	commitAttempted := false
	err := foundationdb.TraceTransaction(ctx, func(ctx context.Context) error {
		tx, err := foundationdb.BeginTx(ctx, e.db, nil)
		if err != nil {
			return fmt.Errorf("begin authorization policy transaction: %w", err)
		}
		defer func() { _ = tx.Rollback() }()

		version, err := lockPolicyVersion(ctx, tx)
		if err != nil {
			return err
		}
		current, err := loadRawRules(ctx, tx)
		if err != nil {
			return err
		}
		current, err = canonicalStoredRules(current)
		if err != nil {
			return err
		}
		next, err := transform(copyRules(current))
		if err != nil {
			return err
		}
		next = normalizeRawRules(next)
		if err := validateRawRules(next); err != nil {
			return err
		}
		if err := e.validatePolicySafety(current, next); err != nil {
			return err
		}
		if err := validateActiveSuperAdminSafety(ctx, tx, next); err != nil {
			return err
		}
		if reflect.DeepEqual(current, next) {
			nextVersion = version
			return nil
		}
		if err := replaceRawRulesTx(ctx, tx, next); err != nil {
			return err
		}
		nextVersion = version + 1
		if _, err := tx.ExecContext(ctx, `UPDATE authorization_policy_state
		SET version = ?, updated_at = CURRENT_TIMESTAMP(6)
		WHERE policy_key = ?`, nextVersion, globalPolicyKey); err != nil {
			return fmt.Errorf("advance authorization policy version: %w", err)
		}
		commitAttempted = true
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit authorization policy transaction: %w", err)
		}

		changed = true
		return nil
	})
	if err != nil {
		if commitAttempted {
			e.setSyncError(err)
		}
		return false, err
	}
	local, _, syncErr, _, _ := e.syncSnapshot()
	if !changed && local == nextVersion && syncErr == nil {
		return false, nil
	}
	e.setDatabaseVersion(nextVersion)
	if changed {
		e.publishPolicyChange(nextVersion)
	}
	return changed, e.reloadCommittedVersion(ctx, nextVersion)
}

func lockPolicyVersion(ctx context.Context, tx *sql.Tx) (uint64, error) {
	var version uint64
	if err := tx.QueryRowContext(ctx, `SELECT version FROM authorization_policy_state
		WHERE policy_key = ? FOR UPDATE`, globalPolicyKey).Scan(&version); err != nil {
		return 0, fmt.Errorf("lock authorization policy version: %w", err)
	}
	return version, nil
}

func (e *Engine) currentPolicyVersion(ctx context.Context) (uint64, error) {
	var version uint64
	const query = "SELECT version FROM authorization_policy_state WHERE policy_key = ?"
	var err error
	if conn := foundationdb.BoundConnection(ctx, e.db); conn != nil {
		err = foundationdb.ScanBoundRow(ctx, conn, query, []any{globalPolicyKey}, &version)
	} else {
		err = e.sqlConn.QueryRowCtx(ctx, &version, query, globalPolicyKey)
	}
	if err != nil {
		return 0, fmt.Errorf("read authorization policy version: %w", err)
	}
	return version, nil
}

func loadRawRules(ctx context.Context, queryer policyQueryer) ([]authz.RawRule, error) {
	rows, err := queryer.QueryContext(ctx, `SELECT ptype, v0, v1, v2, v3, v4, v5
		FROM authorization_casbin_rules ORDER BY rule_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	rules := make([]authz.RawRule, 0)
	for rows.Next() {
		values := make([]string, 6)
		var ptype string
		if err := rows.Scan(&ptype, &values[0], &values[1], &values[2], &values[3], &values[4], &values[5]); err != nil {
			return nil, err
		}
		for len(values) > 0 && values[len(values)-1] == "" {
			values = values[:len(values)-1]
		}
		rules = append(rules, authz.RawRule{PType: ptype, Values: values})
	}
	return rules, rows.Err()
}

func replaceRawRulesTx(ctx context.Context, tx *sql.Tx, rules []authz.RawRule) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM authorization_casbin_rules`); err != nil {
		return fmt.Errorf("clear authorization policies: %w", err)
	}
	for _, rule := range rules {
		values := padded(trimmedValues(rule.Values))
		ruleHash, err := fingerprint(strings.TrimSpace(rule.PType), values)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO authorization_casbin_rules
			(rule_hash, ptype, v0, v1, v2, v3, v4, v5)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			ruleHash, strings.TrimSpace(rule.PType), values[0], values[1], values[2], values[3], values[4], values[5]); err != nil {
			return fmt.Errorf("insert authorization policy: %w", err)
		}
	}
	return nil
}

// readPolicySnapshot reads version and rules in one MySQL MVCC snapshot.
func (e *Engine) readPolicySnapshot(ctx context.Context) (version uint64, rules []authz.RawRule, err error) {
	err = foundationdb.TraceTransaction(ctx, func(ctx context.Context) error {
		tx, err := foundationdb.BeginTx(ctx, e.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := tx.QueryRowContext(ctx, "SELECT version FROM authorization_policy_state WHERE policy_key = ?", globalPolicyKey).Scan(&version); err != nil {
			return err
		}
		rules, err = loadRawRules(ctx, tx)
		if err != nil {
			return err
		}
		return tx.Commit()
	})
	return version, rules, err
}

// reloadStablePolicy runs under adminMu. Only a confirmed independent
// candidate can become active; a failed reload cannot grant permissions.
func (e *Engine) reloadStablePolicy(parent context.Context, minimum uint64) (err error) {
	timeout := e.cluster.ReloadTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	defer func() {
		if err != nil {
			e.setSyncError(err)
		}
	}()
	for attempt := 0; attempt < 3; attempt++ {
		version, rules, err := e.readPolicySnapshot(ctx)
		if err != nil {
			return err
		}
		local, known, _, _, _ := e.syncSnapshot()
		if version < minimum || version < local || version < known {
			return fmt.Errorf("authorization policy version regressed")
		}
		e.setDatabaseVersion(version)
		candidate, err := e.buildSnapshot(rules)
		if err != nil {
			return err
		}
		latest, err := e.currentPolicyVersion(ctx)
		if err != nil {
			return err
		}
		e.setDatabaseVersion(latest)
		if latest < version {
			return fmt.Errorf("authorization policy version regressed")
		}
		if latest == version {
			if err := ctx.Err(); err != nil {
				return err
			}
			e.publishSnapshot(candidate, version)
			return nil
		}
	}
	return fmt.Errorf("authorization policy changed during bounded reload")
}

func (e *Engine) reloadCommittedVersion(parent context.Context, version uint64) error {
	return e.reloadStablePolicy(parent, version)
}

func (e *Engine) reconcilePolicyVersion(parent context.Context, hintedVersion uint64) {
	ctx, cancel := context.WithTimeout(parent, e.cluster.ReloadTimeout)
	defer cancel()
	err := e.withPolicyLock(ctx, func(ctx context.Context) error {
		return e.reconcileLocked(ctx, hintedVersion)
	})
	if err != nil && parent.Err() == nil {
		e.setSyncError(err)
	}
}

func (e *Engine) reconcileLocked(ctx context.Context, hintedVersion uint64) error {
	version, err := e.currentPolicyVersion(ctx)
	if err != nil {
		e.setSyncError(err)
		return nil
	}
	// Pub/Sub is only a wake-up hint. The database is authoritative.
	if hintedVersion > version {
		logx.WithContext(ctx).Infof("authorization policy notification is ahead of database: hinted=%d database=%d", hintedVersion, version)
	}
	e.setDatabaseVersion(version)
	local, _, syncErr, lastSync, _ := e.syncSnapshot()
	if version == local && syncErr == nil && !lastSync.IsZero() {
		e.setSyncSuccess(time.Now().UTC())
		return nil
	}
	if version < local {
		e.setSyncError(fmt.Errorf("authorization policy version regressed"))
		return nil
	}
	return e.reloadStablePolicy(ctx, version)
}

func (e *Engine) watchPolicyChanges(ctx context.Context) {
	defer e.wg.Done()
	for ctx.Err() == nil {
		pubsub := e.redis.Subscribe(ctx, e.cluster.Channel)
		if _, err := pubsub.Receive(ctx); err != nil {
			_ = pubsub.Close()
			e.setWatcherConnected(false)
			if !errors.Is(err, context.Canceled) {
				logx.WithContext(ctx).Errorf("subscribe authorization policy changes: %v", err)
			}
			if !sleepContext(ctx, time.Second) {
				return
			}
			continue
		}
		e.setWatcherConnected(true)
		e.reconcilePolicyVersion(ctx, 0)

		messages := pubsub.Channel()
		reconnect := false
		for !reconnect {
			select {
			case <-ctx.Done():
				_ = pubsub.Close()
				e.setWatcherConnected(false)
				return
			case message, ok := <-messages:
				if !ok {
					_ = pubsub.Close()
					e.setWatcherConnected(false)
					reconnect = true
					continue
				}
				var change policyChangeMessage
				if err := json.Unmarshal([]byte(message.Payload), &change); err != nil {
					logx.WithContext(ctx).Errorf("ignore invalid authorization policy notification: %v", err)
					continue
				}
				local, _, _, _, _ := e.syncSnapshot()
				if change.Version <= local || change.Source == e.cluster.InstanceID {
					continue
				}
				e.reconcilePolicyVersion(ctx, change.Version)
			}
		}
		if !sleepContext(ctx, time.Second) {
			return
		}
	}
}

func (e *Engine) pollPolicyVersion(ctx context.Context) {
	defer e.wg.Done()
	ticker := time.NewTicker(e.cluster.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.reconcilePolicyVersion(ctx, 0)
		}
	}
}

func (e *Engine) publishPolicyChange(version uint64) {
	if !e.clusterEnabled || e.redis == nil {
		return
	}
	payload, err := json.Marshal(policyChangeMessage{
		Version:   version,
		Source:    e.cluster.InstanceID,
		ChangedAt: time.Now().UTC(),
	})
	if err != nil {
		logx.Errorf("encode authorization policy notification: %v", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), e.cluster.PublishTimeout)
	defer cancel()
	publishErr := e.redis.Publish(ctx, e.cluster.Channel, payload).Err()
	if err := publishErr; err != nil {
		logx.Errorf("publish authorization policy notification: %v", err)
	}
}

// canonicalStoredRules validates the original rows before collapsing aliases.
// Equivalent UUID subjects denote the same account; identical logical rules
// are a set, not independent grants or memberships. New input still goes
// through strict validation and rejects duplicates after normalization.
func canonicalStoredRules(rules []authz.RawRule) ([]authz.RawRule, error) {
	if err := validateRawRules(rules); err != nil {
		return nil, err
	}
	normalized := normalizeRawRules(rules)
	result := normalized[:0]
	for _, rule := range normalized {
		if len(result) == 0 || !reflect.DeepEqual(result[len(result)-1], rule) {
			result = append(result, rule)
		}
	}
	return result, nil
}

func normalizeRawRules(rules []authz.RawRule) []authz.RawRule {
	result := canonicalPolicyRules(rules)
	for index := range result {
		result[index].PType = strings.TrimSpace(result[index].PType)
		result[index].Values = trimmedValues(result[index].Values)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].PType == result[j].PType {
			return strings.Join(result[i].Values, "\x00") < strings.Join(result[j].Values, "\x00")
		}
		return result[i].PType < result[j].PType
	})
	return result
}

// Normalize a copy before validation or persistence. Invalid field counts
// remain the responsibility of the existing Engine validator.
func canonicalPolicyRules(rules []authz.RawRule) []authz.RawRule {
	result := copyRules(rules)
	for i := range result {
		if len(result[i].Values) > 0 {
			result[i].Values[0] = authz.NormalizePrincipal(result[i].Values[0])
		}
	}
	return result
}

func copyRules(rules []authz.RawRule) []authz.RawRule {
	result := make([]authz.RawRule, len(rules))
	for index, rule := range rules {
		result[index] = authz.RawRule{PType: rule.PType, Values: append([]string(nil), rule.Values...)}
	}
	return result
}

func sleepContext(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
