package resources

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/oublie6/awesome-zero-platform/server/foundation/cache"
	"github.com/oublie6/awesome-zero-platform/server/foundation/database"
	"github.com/redis/go-redis/v9"
)

type testDB struct {
	onClose func()
}

func (d *testDB) DB() *sql.DB                { return nil }
func (d *testDB) Ping(context.Context) error { return nil }
func (d *testDB) Close() error {
	d.onClose()
	return nil
}
func (d *testDB) WithinTransaction(context.Context, func(context.Context, *sql.Tx) error) error {
	return nil
}

type testRedis struct {
	onClose func()
}

func (r *testRedis) Client() *redis.Client      { return nil }
func (r *testRedis) Ping(context.Context) error { return nil }
func (r *testRedis) Close() error {
	r.onClose()
	return nil
}

func testConfig() (Config, Bindings) {
	db := database.Config{Database: "platform", User: "app", Password: "test-secret", ParseTime: true}
	redisCfg := cache.Config{Addr: "127.0.0.1:6379"}
	optional := redisCfg
	optional.Optional = true
	return Config{
		MySQL: map[string]database.Config{"b": db, "a": db},
		Redis: map[string]cache.Config{"main": redisCfg, "z": optional},
	}, Bindings{Database: "a", SessionRedis: "main", CacheRedis: "main"}
}

func TestOpenAndReverseClose(t *testing.T) {
	cfg, b := testConfig()
	var closed []string
	dbCount := 0
	r, err := Open(context.Background(), cfg, b, Openers{
		MySQL: func(context.Context, database.Config) (database.Handle, error) {
			dbCount++
			name := "mysql-a"
			if dbCount == 2 {
				name = "mysql-b"
			}
			return &testDB{onClose: func() { closed = append(closed, name) }}, nil
		},
		Redis: func(_ context.Context, cfg cache.Config) (cache.Handle, error) {
			name := "redis-main"
			if cfg.Optional {
				name = "redis-z"
			}
			return &testRedis{onClose: func() { closed = append(closed, name) }}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.RequiredProbes()) != 3 {
		t.Fatal("optional resource entered readiness")
	}
	if _, err := r.MySQLHandle("missing"); err == nil {
		t.Fatal("missing client accepted")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(closed, []string{"redis-z", "redis-main", "mysql-b", "mysql-a"}) {
		t.Fatalf("close order: %v", closed)
	}
	if _, err := r.RedisHandle("main"); err == nil {
		t.Fatal("closed client accepted")
	}
}

func TestRollbackAndCredentialRedaction(t *testing.T) {
	cfg, b := testConfig()
	closed := 0
	r, err := Open(context.Background(), cfg, b, Openers{
		MySQL: func(context.Context, database.Config) (database.Handle, error) {
			return &testDB{onClose: func() { closed++ }}, nil
		},
		Redis: func(context.Context, cache.Config) (cache.Handle, error) {
			return nil, errors.New("private-driver-payload")
		},
	})
	if r != nil || err == nil || closed != 2 || strings.Contains(err.Error(), "private-driver-payload") {
		t.Fatalf("bad rollback: closed=%d error=%v", closed, err)
	}
}

func TestValidateReferencesAndSecretSources(t *testing.T) {
	cfg, b := testConfig()
	b.SessionRedis = "z"
	if _, err := cfg.Prepare(b); err == nil {
		t.Fatal("optional platform session accepted")
	}
	b.SessionRedis = "main"
	item := cfg.MySQL["a"]
	item.PasswordEnv = "PC_TEST_PASSWORD"
	cfg.MySQL["a"] = item
	if _, err := cfg.Prepare(b); err == nil {
		t.Fatal("ambiguous password source accepted")
	}
	item.Password = ""
	cfg.MySQL["a"] = item
	t.Setenv("PC_TEST_PASSWORD", "test-env-password")
	prepared, err := cfg.Prepare(b)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.MySQL["a"].Password != "test-env-password" || cfg.MySQL["a"].Password != "" {
		t.Fatal("secret resolution or config isolation failed")
	}
}
