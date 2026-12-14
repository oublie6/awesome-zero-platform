package casbinmysql

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/oublie6/awesome-zero-platform/server/foundation/database"
	"github.com/oublie6/awesome-zero-platform/server/platform/authz"
)

// Coordinator is the deployed policy boundary. Keep the low-level Engine
// private so application callers cannot bypass role-owner validation.
type Coordinator struct {
	engine *Engine
	roles  authz.RoleCatalog
}

func NewCoordinator(engine *Engine, roles authz.RoleCatalog) (*Coordinator, error) {
	if engine == nil || engine.db == nil || roles == nil {
		return nil, fmt.Errorf("casbin engine and role catalog are required")
	}
	return &Coordinator{engine: engine, roles: roles}, nil
}

func (c *Coordinator) requirePrincipal(ctx context.Context, subject string) error {
	if _, err := uuid.Parse(strings.TrimSpace(subject)); err == nil {
		return nil // Identity owns UUID account principals.
	}
	return c.roles.RequireRole(ctx, strings.TrimSpace(subject))
}

func (c *Coordinator) requireRole(ctx context.Context, role string) error {
	return c.roles.RequireRole(ctx, strings.TrimSpace(role))
}

func (c *Coordinator) Enforce(ctx context.Context, subject, resource, action string) (bool, error) {
	return c.engine.Enforce(ctx, authz.NormalizePrincipal(subject), resource, action)
}

func (c *Coordinator) EngineInfo(ctx context.Context) authz.EngineInfo {
	return c.engine.EngineInfo(ctx)
}

func (c *Coordinator) ModelText(ctx context.Context) string {
	return c.engine.ModelText(ctx)
}

func (c *Coordinator) ValidateRawRules(ctx context.Context, rules []authz.RawRule) error {
	return c.engine.ValidateRawRules(ctx, canonicalPolicyRules(rules))
}

func (c *Coordinator) PermissionsForRole(ctx context.Context, role string) ([]authz.Permission, error) {
	return c.engine.PermissionsForRole(ctx, role)
}

func (c *Coordinator) Explain(ctx context.Context, subject, resource, action string) (authz.Explanation, error) {
	return c.engine.Explain(ctx, authz.NormalizePrincipal(subject), resource, action)
}

func (c *Coordinator) AddRoleForUser(ctx context.Context, accountID, role string) (bool, error) {
	return c.withBoolMutation(ctx, func(lockCtx context.Context) (bool, error) {
		if err := c.requirePrincipal(lockCtx, accountID); err != nil {
			return false, err
		}
		if err := c.requireRole(lockCtx, role); err != nil {
			return false, err
		}
		return c.engine.AddRoleForUser(lockCtx, authz.NormalizePrincipal(accountID), role)
	})
}

func (c *Coordinator) DeleteRoleForUser(ctx context.Context, accountID, role string) (bool, error) {
	return c.withBoolMutation(ctx, func(lockCtx context.Context) (bool, error) {
		return c.engine.DeleteRoleForUser(lockCtx, authz.NormalizePrincipal(accountID), role)
	})
}

func (c *Coordinator) AddPermissionForRole(ctx context.Context, role, resource, action string) (bool, error) {
	return c.withBoolMutation(ctx, func(lockCtx context.Context) (bool, error) {
		if err := c.requireRole(lockCtx, role); err != nil {
			return false, err
		}
		return c.engine.AddPermissionForRole(lockCtx, role, resource, action)
	})
}

func (c *Coordinator) DeletePermissionForRole(ctx context.Context, role, resource, action string) (bool, error) {
	return c.withBoolMutation(ctx, func(lockCtx context.Context) (bool, error) {
		return c.engine.DeletePermissionForRole(lockCtx, role, resource, action)
	})
}

func (c *Coordinator) DeleteUser(ctx context.Context, accountID string) (bool, error) {
	return c.withBoolMutation(ctx, func(lockCtx context.Context) (bool, error) {
		return c.engine.DeleteUser(lockCtx, authz.NormalizePrincipal(accountID))
	})
}

func (c *Coordinator) DeleteRole(ctx context.Context, role string) (bool, error) {
	return c.withBoolMutation(ctx, func(lockCtx context.Context) (bool, error) {
		return c.engine.DeleteRole(lockCtx, role)
	})
}

func (c *Coordinator) ReplaceRawRules(ctx context.Context, rules []authz.RawRule) error {
	return c.withMutation(ctx, func(lockCtx context.Context) error {
		rules = canonicalPolicyRules(rules)
		if err := c.engine.ValidateRawRules(lockCtx, rules); err != nil {
			return err
		}
		// Validate each distinct role once, under the same lock as the write.
		required := make(map[string]struct{})
		for _, rule := range rules {
			subject := strings.TrimSpace(rule.Values[0])
			if _, err := uuid.Parse(subject); err != nil {
				required[subject] = struct{}{}
			}
			if strings.TrimSpace(rule.PType) == "g" {
				required[strings.TrimSpace(rule.Values[1])] = struct{}{}
			}
		}
		for role := range required {
			if err := c.requireRole(lockCtx, role); err != nil {
				return err
			}
		}
		return c.engine.ReplaceRawRules(lockCtx, rules)
	})
}

func (c *Coordinator) ReplacePermissionsForRole(ctx context.Context, role string, permissions []authz.Permission) error {
	return c.withMutation(ctx, func(lockCtx context.Context) error {
		if err := c.requireRole(lockCtx, role); err != nil {
			return err
		}
		return c.engine.ReplacePermissionsForRole(lockCtx, role, permissions)
	})
}

func (c *Coordinator) ReplaceRolesForUser(ctx context.Context, accountID string, roles []string) error {
	return c.withMutation(ctx, func(lockCtx context.Context) error {
		if err := c.requirePrincipal(lockCtx, accountID); err != nil {
			return err
		}
		for _, role := range roles {
			if err := c.requireRole(lockCtx, role); err != nil {
				return err
			}
		}
		return c.engine.ReplaceRolesForUser(lockCtx, authz.NormalizePrincipal(accountID), roles)
	})
}

func (c *Coordinator) withBoolMutation(ctx context.Context, fn func(context.Context) (bool, error)) (bool, error) {
	var changed bool
	err := c.withMutation(ctx, func(lockCtx context.Context) error {
		var err error
		changed, err = fn(lockCtx)
		return err
	})
	return changed, err
}

func (c *Coordinator) withMutation(ctx context.Context, fn func(context.Context) error) error {
	return database.WithAdvisoryLock(
		ctx,
		c.engine.db,
		authz.SuperAdminMutationLock,
		10*time.Second,
		fn,
	)
}

var (
	_ authz.Authorizer    = (*Coordinator)(nil)
	_ authz.PolicyManager = (*Coordinator)(nil)
	_ authz.Administrator = (*Coordinator)(nil)
)

func (c *Coordinator) ListRawRules(ctx context.Context) ([]authz.RawRule, error) {
	var queryer policyQueryer = c.engine.db
	if conn := database.BoundConnection(ctx, c.engine.db); conn != nil {
		queryer = conn
	}
	rules, err := loadRawRules(ctx, queryer)
	if err != nil {
		return nil, err
	}
	return normalizeRawRules(rules), nil
}

func (c *Coordinator) UsersForRole(ctx context.Context, role string) ([]string, error) {
	rules, err := c.ListRawRules(ctx)
	if err != nil {
		return nil, err
	}
	snapshot, err := c.engine.buildSnapshot(rules)
	if err != nil {
		return nil, err
	}
	users, err := snapshot.GetUsersForRole(strings.TrimSpace(role))
	sort.Strings(users)
	return users, err
}

func (c *Coordinator) RolesForUser(ctx context.Context, accountID string) ([]string, error) {
	rules, err := c.ListRawRules(ctx)
	if err != nil {
		return nil, err
	}
	snapshot, err := c.engine.buildSnapshot(rules)
	if err != nil {
		return nil, err
	}
	roles, err := snapshot.GetImplicitRolesForUser(authz.NormalizePrincipal(accountID))
	sort.Strings(roles)
	return roles, err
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
