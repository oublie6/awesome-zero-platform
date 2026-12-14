//go:build integration

package casbinmysql

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/oublie6/awesome-zero-platform/server/platform/authz"
)

type storedPrincipalCatalog struct {
	role string
}

func (c storedPrincipalCatalog) RequireRole(_ context.Context, role string) error {
	if role != c.role {
		return fmt.Errorf("unknown fixture role")
	}
	return nil
}

func TestStoredPrincipalCompatibilityAcrossPolicyWrites(t *testing.T) {
	db, _ := openClusterIntegrationDependencies(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	accountID, otherID := uuid.NewString(), uuid.NewString()
	legacyID := strings.ToUpper(accountID)
	otherLegacy := strings.ReplaceAll(otherID, "-", "")
	role := "legacy_" + uuid.NewString()
	const resource = "/integration/stored-principal"
	// Insert historical spellings in the disposable integration database,
	// retaining existing rules and the ordinary policy version contract.
	fixtures := []authz.RawRule{
		{PType: "g", Values: []string{legacyID, role}},
		{PType: "g", Values: []string{accountID, role}},
		{PType: "g", Values: []string{otherLegacy, role}},
		{PType: "p", Values: []string{role, resource, "GET"}},
		{PType: "p", Values: []string{legacyID, resource + "/profile", "GET"}},
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	version, err := lockPolicyVersion(ctx, tx)
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range fixtures {
		values := padded(rule.Values)
		hash, err := fingerprint(rule.PType, values)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO authorization_casbin_rules
			(rule_hash, ptype, v0, v1, v2, v3, v4, v5) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			hash, rule.PType, values[0], values[1], values[2], values[3], values[4], values[5]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE authorization_policy_state SET version = ? WHERE policy_key = ?", version+1, globalPolicyKey); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	engine, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	defer cleanupClusterPolicy(engine, accountID, role)
	defer cleanupClusterPolicy(engine, otherID, "")
	coordinator, err := NewCoordinator(engine, storedPrincipalCatalog{role: role})
	if err != nil {
		t.Fatal(err)
	}
	for _, subject := range []string{accountID, legacyID, otherID, otherLegacy} {
		roles, err := coordinator.RolesForUser(ctx, subject)
		if err != nil || !reflect.DeepEqual(roles, []string{role}) {
			t.Fatalf("stored membership mismatch: %v %v", roles, err)
		}
		allowed, err := coordinator.Enforce(ctx, subject, resource, "GET")
		if err != nil || !allowed {
			t.Fatalf("stored policy mismatch: allowed=%v err=%v", allowed, err)
		}
	}
	users, err := coordinator.UsersForRole(ctx, role)
	if err != nil || len(users) != 2 {
		t.Fatalf("equivalent stored members must count once: %v %v", users, err)
	}
	changed, err := coordinator.AddRoleForUser(ctx, legacyID, role)
	if err != nil || changed || engine.EngineInfo(ctx).LocalPolicyVersion != version+1 {
		t.Fatalf("equivalent membership must remain a no-op: changed=%v err=%v", changed, err)
	}
	if err := coordinator.ReplaceRolesForUser(ctx, otherID, nil); err != nil {
		t.Fatal(err)
	}
	if changed, err := coordinator.DeleteRoleForUser(ctx, accountID, role); err != nil || !changed {
		t.Fatalf("stored membership removal: changed=%v err=%v", changed, err)
	}
	if changed, err := coordinator.DeleteUser(ctx, legacyID); err != nil || !changed {
		t.Fatalf("stored direct policy removal: changed=%v err=%v", changed, err)
	}
	reloaded, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	for _, subject := range []string{accountID, legacyID, otherID, otherLegacy} {
		for _, path := range []string{resource, resource + "/profile"} {
			if allowed, err := reloaded.Enforce(ctx, subject, path, "GET"); err != nil || allowed {
				t.Fatalf("removed policy remained after reload: allowed=%v err=%v", allowed, err)
			}
		}
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM authorization_casbin_rules WHERE ptype = 'g' AND v1 = ?", role).Scan(&count); err != nil || count != 0 {
		t.Fatalf("stored memberships remain: count=%d err=%v", count, err)
	}
}
