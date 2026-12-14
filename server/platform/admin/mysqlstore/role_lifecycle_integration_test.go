//go:build integration

package mysqlstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/oublie6/awesome-zero-platform/server/foundation/cache"
	"github.com/oublie6/awesome-zero-platform/server/foundation/database"
	"github.com/oublie6/awesome-zero-platform/server/platform/admin"
	"github.com/oublie6/awesome-zero-platform/server/platform/authn/adapter/redissession"
	"github.com/oublie6/awesome-zero-platform/server/platform/authz"
	"github.com/oublie6/awesome-zero-platform/server/platform/authz/adapter/casbinmysql"
	"github.com/oublie6/awesome-zero-platform/server/platform/identity"
	"github.com/redis/go-redis/v9"
)

func TestRoleDeleteAndRecreateWithUnavailableCache(t *testing.T) {
	if os.Getenv("APP_API_INTEGRATION") != "1" {
		t.Skip("requires disposable MySQL and Redis integration services")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dbConfig := database.Config{Addr: "127.0.0.1:3306", Database: "awesome_zero_platform", User: "app_local", Password: "local-dev-only-mysql-password", ParseTime: true}
	dbConfig.MaxOpenConns, dbConfig.MaxIdleConns = 1, 1
	dbConfig.Prepare()
	db, err := database.Open(ctx, dbConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	redisAdmin := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", Password: "local-dev-only-redis-password"})
	defer redisAdmin.Close()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	user := "pc-role-cache-" + suffix
	cfg := cache.Config{Addr: "127.0.0.1:6379", Username: user, Password: "test-only-" + user, Model: cache.ModelConfig{Enabled: true, KeyPrefix: user, TTL: time.Minute, NotFoundTTL: time.Second}}
	cfg.Prepare()
	if err := redisAdmin.Do(ctx, "ACL", "SETUSER", user, "on", ">"+cfg.Password, "~"+user+":*", "+@all").Err(); err != nil {
		t.Fatal(err)
	}
	defer redisAdmin.Do(context.Background(), "ACL", "DELUSER", user)
	h, err := cache.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	mc, err := cache.NewModelCache(cfg, "admin", admin.ErrNotFound, h.Client())
	if err != nil {
		t.Fatal(err)
	}
	repo, err := NewCached(db.DB(), mc)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := casbinmysql.New(db.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	coordinator, err := casbinmysql.NewCoordinator(engine, repo)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := redissession.New(redisAdmin, "pc-role-sessions-"+suffix+":")
	if err != nil {
		t.Fatal(err)
	}
	svc, err := admin.NewService(identity.NewService(db), coordinator, sessions, repo, admin.Config{})
	if err != nil {
		t.Fatal(err)
	}
	role := admin.Role{Code: "pc_role_" + suffix, DisplayName: "Original"}
	defer func() {
		_, _ = coordinator.DeleteRole(context.Background(), role.Code)
		_ = repo.DeleteRole(context.Background(), role.Code)
	}()
	// A probe must wait for the pool before taking the engine mutex, or
	// the writer holding the only connection would wait for itself.
	probeDone := make(chan error, 1)
	probeStarted := false
	err = repo.WithSuperAdminLock(ctx, func(lockCtx context.Context) error {
		baseline := db.DB().Stats().WaitCount
		probeStarted = true
		go func() { probeDone <- engine.Ping(ctx) }()
		deadline := time.NewTimer(time.Second)
		defer deadline.Stop()
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for db.DB().Stats().WaitCount <= baseline {
			select {
			case <-deadline.C:
				return errors.New("policy probe did not wait for the single connection")
			case <-ticker.C:
			}
		}
		_, err := svc.CreateRole(lockCtx, role, admin.Actor{})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if probeStarted {
		select {
		case err := <-probeDone:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("probe did not resume after lock release")
		}
	}
	if err := svc.ReplaceRolePermissions(ctx, role.Code, []authz.Permission{{Resource: "/pc/private", Action: "GET"}}, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if err := redisAdmin.Do(ctx, "ACL", "SETUSER", user, "-del").Err(); err != nil {
		t.Fatal(err)
	}
	if err := mc.DelCtx(ctx, mc.Key("role", role.Code)); err == nil {
		t.Fatal("fixture did not deny Redis DEL")
	}
	if err := svc.DeleteRole(ctx, role.Code, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetRole(ctx, role.Code); !errors.Is(err, admin.ErrNotFound) {
		t.Fatalf("metadata remains: %v", err)
	}
	if err := svc.DeleteRole(ctx, role.Code, admin.Actor{}); err != nil {
		t.Fatal("delete retry failed:", err)
	}
	if err := svc.ReplaceRolePermissions(ctx, role.Code, []authz.Permission{{Resource: "/pc/private", Action: "GET"}}, admin.Actor{}); !errors.Is(err, admin.ErrNotFound) {
		t.Fatalf("deleted role can be granted: %v", err)
	}
	// Every deployed grant and assignment path must reject a deleted role.
	subject := uuid.NewString()
	if changed, err := coordinator.AddPermissionForRole(ctx, role.Code, "/pc/private", "GET"); changed || !errors.Is(err, admin.ErrNotFound) {
		t.Fatalf("orphan grant: changed=%v error=%v", changed, err)
	}
	if changed, err := coordinator.AddRoleForUser(ctx, subject, role.Code); changed || !errors.Is(err, admin.ErrNotFound) {
		t.Fatalf("orphan membership: changed=%v error=%v", changed, err)
	}
	if err := coordinator.ReplacePermissionsForRole(ctx, role.Code, []authz.Permission{{Resource: "/pc/private", Action: "GET"}}); !errors.Is(err, admin.ErrNotFound) {
		t.Fatalf("orphan replacement: %v", err)
	}
	if err := coordinator.ReplaceRolesForUser(ctx, subject, []string{role.Code}); !errors.Is(err, admin.ErrNotFound) {
		t.Fatalf("orphan membership replacement: %v", err)
	}
	rules, err := coordinator.ListRawRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, extra := range []authz.RawRule{
		{PType: "p", Values: []string{role.Code, "/pc/private", "GET"}},
		{PType: "g", Values: []string{subject, role.Code}},
		{PType: "g", Values: []string{role.Code, admin.SuperAdminRole}},
	} {
		if err := coordinator.ReplaceRawRules(ctx, append(append([]authz.RawRule(nil), rules...), extra)); !errors.Is(err, admin.ErrNotFound) {
			t.Fatalf("orphan raw replacement: %v", err)
		}
	}
	// The intentionally low-level Engine simulates legacy data predating
	// the deployed contract. The role owner must clean it before recreation.
	if _, err := engine.AddPermissionForRole(ctx, role.Code, "/pc/private", "GET"); err != nil {
		t.Fatal(err)
	}
	role.DisplayName = "Recreated"
	if _, err := svc.CreateRole(ctx, role, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if allowed, err := engine.Enforce(ctx, role.Code, "/pc/private", "GET"); err != nil || allowed {
		t.Fatalf("recreated role inherited old privilege: allowed=%v err=%v", allowed, err)
	}
	// Bootstrap/initial role assignment must also use the held connection
	// for Identity's explicit transaction, not a second pool checkout.
	account, err := svc.CreateAccount(ctx, identity.CreateAccountInput{
		Identity:    identity.Identity{Username: "pc_" + suffix[:12]},
		DisplayName: "Scoped account",
		Status:      identity.StatusActive,
		Password:    "test-only-password",
	}, []string{role.Code}, admin.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = coordinator.DeleteUser(context.Background(), account.ID)
		_, _ = db.DB().Exec("DELETE FROM identity_password_credentials WHERE account_id = ?", account.ID)
		_, _ = db.DB().Exec("DELETE FROM identity_accounts WHERE account_id = ?", account.ID)
	}()
	for _, input := range []string{account.ID, " " + account.ID + " ", strings.ToUpper(account.ID)} {
		if roles, err := coordinator.RolesForUser(ctx, input); err != nil || len(roles) != 1 || roles[0] != role.Code {
			t.Fatalf("scoped account membership: %v %v", roles, err)
		}
	}
	for _, input := range []string{role.Code, " " + role.Code + " "} {
		if users, err := coordinator.UsersForRole(ctx, input); err != nil || len(users) != 1 || users[0] != account.ID {
			t.Fatalf("scoped role membership: %v %v", users, err)
		}
	}
	if _, err := svc.SetAccountEnabled(ctx, account.ID, false, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if stats := db.DB().Stats(); stats.InUse != 0 {
		t.Fatalf("connection leaked: %+v", stats)
	}
}
