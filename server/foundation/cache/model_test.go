package cache

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/redis/go-redis/v9"
)

var errModelNotFound = errors.New("model not found")

func TestDisabledModelCacheInvokesLoader(t *testing.T) {
	modelCache, err := NewModelCache(Config{}, "identity", errModelNotFound)
	if err != nil {
		t.Fatalf("NewModelCache() error = %v", err)
	}

	loads := 0
	var value string
	err = modelCache.TakeCtx(context.Background(), &value, modelCache.Key("id", "1"), func(_ context.Context, target any) error {
		loads++
		*target.(*string) = "database"
		return nil
	})
	if err != nil {
		t.Fatalf("TakeCtx() error = %v", err)
	}
	if loads != 1 || value != "database" {
		t.Fatalf("loads=%d value=%q, want 1/database", loads, value)
	}
	if err := modelCache.DelCtx(context.Background(), "unused"); err != nil {
		t.Fatalf("DelCtx() disabled cache error = %v", err)
	}
}

func TestModelCacheDelegatesAndDeduplicatesInvalidation(t *testing.T) {
	backend := &fakeModelCache{notFound: errModelNotFound}
	modelCache, err := NewModelCacheWithBackend(backend, "platform:model", errModelNotFound)
	if err != nil {
		t.Fatalf("NewModelCacheWithBackend() error = %v", err)
	}

	key := modelCache.Key("username", "张 三@example.com")
	if key != "platform:model:username:%E5%BC%A0+%E4%B8%89%40example.com" {
		t.Fatalf("Key() = %q", key)
	}

	var value string
	if err := modelCache.TakeCtx(context.Background(), &value, key, func(_ context.Context, target any) error {
		*target.(*string) = "loaded"
		return nil
	}); err != nil {
		t.Fatalf("TakeCtx() error = %v", err)
	}
	if value != "loaded" || backend.takeKey != key {
		t.Fatalf("value=%q takeKey=%q", value, backend.takeKey)
	}

	if err := modelCache.DelCtx(context.Background(), "a", "", "a", "b"); err != nil {
		t.Fatalf("DelCtx() error = %v", err)
	}
	if !reflect.DeepEqual(backend.deleted, []string{"a", "b"}) {
		t.Fatalf("deleted=%v, want [a b]", backend.deleted)
	}
	if !modelCache.IsNotFound(errModelNotFound) {
		t.Fatal("IsNotFound() = false, want true")
	}
}

type fakeModelCache struct {
	notFound error
	takeKey  string
	deleted  []string
}

func (f *fakeModelCache) DelCtx(_ context.Context, keys ...string) error {
	f.deleted = append([]string(nil), keys...)
	return nil
}
func (f *fakeModelCache) IsNotFound(err error) bool { return errors.Is(err, f.notFound) }
func (f *fakeModelCache) TakeCtx(ctx context.Context, value any, key string, query func(context.Context, any) error) error {
	f.takeKey = key
	return query(ctx, value)
}
func TestEnabledModelCacheRequiresMatchingOwnedPool(t *testing.T) {
	cfg := Config{Addr: "127.0.0.1:6379", Username: "cache-a", Password: "private-a"}
	cfg.Model.Enabled = true
	cfg.Prepare()
	if _, err := NewModelCache(cfg, "identity", errModelNotFound); err == nil {
		t.Fatal("enabled cache silently created an unowned pool")
	}
	client := redis.NewClient(&redis.Options{Addr: cfg.Addr, Username: cfg.Username, Password: cfg.Password})
	defer client.Close()
	c, err := NewModelCache(cfg, "identity", errModelNotFound, client)
	if err != nil {
		t.Fatal(err)
	}
	if c.backend.(*ownedModelBackend).client != client {
		t.Fatal("cache did not borrow supplied pool")
	}
	other := cfg
	other.Username, other.Password = "cache-b", "private-b"
	if _, err := NewModelCache(other, "identity", errModelNotFound, client); err == nil {
		t.Fatal("incorrect ACL identity accepted")
	}
}
