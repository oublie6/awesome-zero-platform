//go:build integration

package mysqlstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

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
	engine, err := casbinmysql.NewClustered(db.DB(), redisAdmin, casbinmysql.ClusterConfig{Enabled: true, Channel: "pc-role-" + suffix, PollInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if err := engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	coordinator, err := casbinmysql.NewCoordinator(engine)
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
	if _, err := svc.CreateRole(ctx, role, admin.Actor{}); err != nil {
		t.Fatal(err)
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
	// Simulate legacy orphan rules introduced outside the admin contract.
	if _, err := coordinator.AddPermissionForRole(ctx, role.Code, "/pc/private", "GET"); err != nil {
		t.Fatal(err)
	}
	role.DisplayName = "Recreated"
	if _, err := svc.CreateRole(ctx, role, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if allowed, err := engine.Enforce(ctx, role.Code, "/pc/private", "GET"); err != nil || allowed {
		t.Fatalf("recreated role inherited old privilege: allowed=%v err=%v", allowed, err)
	}
}
