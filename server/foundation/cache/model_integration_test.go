//go:build integration

package cache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestOwnedModelCacheACLIsolation(t *testing.T) {
	if os.Getenv("APP_API_INTEGRATION") != "1" {
		t.Skip("requires disposable Redis integration service")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	addr := os.Getenv("APP_REDIS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:6379"
	}
	password := os.Getenv("APP_REDIS_PASSWORD")
	if password == "" {
		password = "local-dev-only-redis-password"
	}
	admin := redis.NewClient(&redis.Options{Addr: addr, Username: os.Getenv("APP_REDIS_USERNAME"), Password: password})
	t.Cleanup(func() { _ = admin.Close() })
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	owner := func(name string) (Config, Handle, *ModelCache) {
		t.Helper()
		user := "pc-cache-" + name + "-" + suffix
		cfg := Config{Addr: addr, Username: user, Password: "test-only-" + user}
		cfg.Model = ModelConfig{Enabled: true, KeyPrefix: user, TTL: time.Minute, NotFoundTTL: time.Second}
		cfg.Prepare()
		if err := admin.Do(ctx, "ACL", "SETUSER", user, "on", ">"+cfg.Password, "~"+user+":*", "+@all").Err(); err != nil {
			t.Fatal("create disposable ACL user failed")
		}
		t.Cleanup(func() {
			_ = admin.Do(context.Background(), "ACL", "DELUSER", user).Err()
		})
		h, err := Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = h.Close() })
		c, err := NewModelCache(cfg, "model", errModelNotFound, h.Client())
		if err != nil {
			t.Fatal(err)
		}
		return cfg, h, c
	}
	aCfg, a, ca := owner("a")
	bCfg, b, cb := owner("b")
	for _, item := range []struct {
		cache *ModelCache
		value string
	}{{ca, "a"}, {cb, "b"}} {
		var value string
		key := item.cache.Key("entity")
		if err := item.cache.TakeCtx(ctx, &value, key, func(v any) error {
			*v.(*string) = item.value
			return nil
		}); err != nil || value != item.value {
			t.Fatalf("cache fill failed: %v", err)
		}
		if err := item.cache.TakeCtx(ctx, &value, key, func(any) error { return errors.New("unexpected load") }); err != nil {
			t.Fatal(err)
		}
	}
	if who, err := a.Client().Do(ctx, "ACL", "WHOAMI").Text(); err != nil || who != aCfg.Username {
		t.Fatal("wrong ACL identity A")
	}
	if who, err := b.Client().Do(ctx, "ACL", "WHOAMI").Text(); err != nil || who != bCfg.Username {
		t.Fatal("wrong ACL identity B")
	}
	if err := a.Client().Get(ctx, cb.Key("entity")).Err(); err == nil || errors.Is(err, redis.Nil) {
		t.Fatal("ACL A could access B's key")
	}
	missing := ca.Key("missing")
	var absent string
	if err := ca.TakeCtx(ctx, &absent, missing, func(any) error { return errModelNotFound }); !errors.Is(err, errModelNotFound) {
		t.Fatal("negative cache did not preserve not-found sentinel")
	}
	if err := ca.TakeCtx(ctx, &absent, missing, func(any) error { return errors.New("unexpected negative reload") }); !errors.Is(err, errModelNotFound) {
		t.Fatal("negative cache hit lost sentinel")
	}
	if err := ca.DelCtx(ctx, missing, ca.Key("entity")); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	var value string
	if err := ca.TakeCtx(ctx, &value, ca.Key("entity"), func(any) error { return nil }); err == nil {
		t.Fatal("closed model cache pool still usable")
	}
	if err := cb.TakeCtx(ctx, &value, cb.Key("entity"), func(any) error { return errors.New("unexpected load") }); err != nil || value != "b" {
		t.Fatal("closing A disrupted B")
	}
	if err := cb.DelCtx(ctx, cb.Key("entity")); err != nil {
		t.Fatal(err)
	}
}
