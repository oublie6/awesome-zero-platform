package casbinmysql

import (
	"context"
	"reflect"
	"testing"

	"github.com/oublie6/awesome-zero-platform/server/platform/authz"
)

func TestCanonicalPolicyRulesPreserveCallerAndRoleNames(t *testing.T) {
	const accountID = "1b2c3d4e-1234-4567-89ab-0123456789ab"
	const formattedID = " 1B2C3D4E-1234-4567-89AB-0123456789AB "
	rules := []authz.RawRule{
		{PType: "g", Values: []string{formattedID, "RoleName"}},
		{PType: "p", Values: []string{" RoleName ", "/test", "GET"}},
		{PType: "g"},
	}
	original := copyRules(rules)
	got := canonicalPolicyRules(rules)
	if !reflect.DeepEqual(rules, original) {
		t.Fatal("caller rules changed")
	}
	if got[0].Values[0] != accountID || got[0].Values[1] != "RoleName" || got[1].Values[0] != "RoleName" {
		t.Fatalf("unexpected canonical rules: %v", got)
	}
	coordinator := &Coordinator{engine: &Engine{}}
	if err := coordinator.ValidateRawRules(context.Background(), rules); err == nil {
		t.Fatal("malformed rule must remain invalid")
	}
	if err := coordinator.ValidateRawRules(context.Background(), []authz.RawRule{
		{PType: "g", Values: []string{formattedID, "RoleName"}},
		{PType: "g", Values: []string{accountID, "RoleName"}},
	}); err == nil {
		t.Fatal("duplicate canonical rules must be rejected")
	}
}

func TestStoredPrincipalCompatibility(t *testing.T) {
	const accountID = "1b2c3d4e-1234-4567-89ab-0123456789ab"
	const legacyID = "1B2C3D4E-1234-4567-89AB-0123456789AB"
	ctx := context.Background()
	rules := []authz.RawRule{
		{PType: "g", Values: []string{legacyID, "ExampleRole"}},
		{PType: "g", Values: []string{accountID, "ExampleRole"}},
		{PType: "p", Values: []string{"ExampleRole", "/example", "GET"}},
		{PType: "p", Values: []string{legacyID, "/example/profile", "GET"}},
	}
	original := copyRules(rules)
	engine := &Engine{}
	snapshot, err := engine.buildSnapshot(rules)
	if err != nil {
		t.Fatal(err)
	}
	engine.publishSnapshot(snapshot, 1)
	coordinator := &Coordinator{engine: engine}
	for _, principal := range []string{accountID, legacyID} {
		for _, resource := range []string{"/example", "/example/profile"} {
			allowed, err := coordinator.Enforce(ctx, principal, resource, "GET")
			if err != nil || !allowed {
				t.Fatalf("stored policy did not retain its account: allowed=%v err=%v", allowed, err)
			}
		}
		roles, err := engine.RolesForUser(ctx, principal)
		if err != nil || !reflect.DeepEqual(roles, []string{"ExampleRole"}) {
			t.Fatalf("roles=%v err=%v", roles, err)
		}
	}
	users, err := engine.UsersForRole(ctx, "ExampleRole")
	if err != nil || !reflect.DeepEqual(users, []string{accountID}) {
		t.Fatalf("users=%v err=%v", users, err)
	}
	logical, err := engine.ListRawRules(ctx)
	if err != nil || len(logical) != 3 {
		t.Fatalf("logical rules=%v err=%v", logical, err)
	}
	if !reflect.DeepEqual(rules, original) {
		t.Fatal("stored rules changed during snapshot construction")
	}
	if _, err := engine.buildSnapshot([]authz.RawRule{{PType: "g"}}); err == nil {
		t.Fatal("invalid stored rule was accepted")
	}
}

func TestStoredRulesPreserveDistinctPermissionsAndRejectMalformedRows(t *testing.T) {
	const accountID = "1b2c3d4e-1234-4567-89ab-0123456789ab"
	const legacyID = "1B2C3D4E1234456789AB0123456789AB"
	rules := []authz.RawRule{
		{PType: "p", Values: []string{legacyID, "/example", "GET"}},
		{PType: "p", Values: []string{accountID, "/example", "POST"}},
		{PType: "p", Values: []string{accountID, "/example", "GET"}},
		{PType: "g", Values: []string{legacyID, protectedSuperAdminRole}},
		{PType: "g", Values: []string{accountID, protectedSuperAdminRole}},
	}
	logical, err := canonicalStoredRules(rules)
	if err != nil || len(logical) != 3 {
		t.Fatalf("canonical policy count=%d err=%v", len(logical), err)
	}
	if directSuperAdminCount(logical) != 1 || len(directSuperAdminAccountIDs(logical)) != 1 {
		t.Fatal("equivalent account representations were counted twice")
	}
	if err := (&Engine{}).ValidateRawRules(context.Background(), rules); err == nil {
		t.Fatal("new imports must reject equivalent duplicate rules")
	}
	if _, err := canonicalStoredRules([]authz.RawRule{rules[0], rules[0]}); err == nil {
		t.Fatal("identical malformed stored duplicates must still be rejected")
	}
}
