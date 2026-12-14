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
