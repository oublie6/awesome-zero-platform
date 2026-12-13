package resources

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/oublie6/awesome-zero-platform/server/foundation/cache"
	"github.com/oublie6/awesome-zero-platform/server/foundation/database"
	"github.com/oublie6/awesome-zero-platform/server/foundation/readiness"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type Openers struct {
	MySQL func(context.Context, database.Config) (database.Handle, error)
	Redis func(context.Context, cache.Config) (cache.Handle, error)
}

// Resources owns pools for the lifetime of an application. Its maps are
// immutable after construction. Consumers must not close borrowed clients.
type Resources struct {
	mysql     map[string]database.Handle
	sql       map[string]sqlx.SqlConn
	redis     map[string]cache.Handle
	probes    []readiness.Probe
	closers   []func() error
	closed    atomic.Bool
	closeOnce sync.Once
	closeErr  error
}

func Open(ctx context.Context, spec Config, bindings Bindings, openers Openers) (*Resources, error) {
	cfg, err := spec.Prepare(bindings)
	if err != nil {
		return nil, err
	}
	if openers.MySQL == nil {
		openers.MySQL = database.Open
	}
	if openers.Redis == nil {
		openers.Redis = cache.Open
	}
	r := &Resources{
		mysql: make(map[string]database.Handle),
		sql:   make(map[string]sqlx.SqlConn),
		redis: make(map[string]cache.Handle),
	}
	fail := func(kind, name string) (*Resources, error) {
		_ = r.Close()
		// Do not expose driver error text, DSNs or credentials.
		return nil, fmt.Errorf("initialize resource %s/%s failed", kind, name)
	}
	for _, name := range sortedKeys(cfg.MySQL) {
		if ctx.Err() != nil {
			return fail("mysql", name)
		}
		item := cfg.MySQL[name]
		h, err := openers.MySQL(ctx, item)
		if err != nil || h == nil {
			if h != nil {
				_ = h.Close()
			}
			return fail("mysql", name)
		}
		r.mysql[name] = h
		if managed, ok := h.(interface{ SqlConn() sqlx.SqlConn }); ok {
			r.sql[name] = managed.SqlConn()
		} else {
			r.sql[name] = database.WrapSqlConn(h.DB())
		}
		r.closers = append(r.closers, h.Close)
		if !item.Optional {
			label := "mysql/" + name
			if name == bindings.Database {
				label = "mysql"
			}
			r.probes = append(r.probes, probe{name: label, ping: h.Ping})
		}
	}
	for _, name := range sortedKeys(cfg.Redis) {
		if ctx.Err() != nil {
			return fail("redis", name)
		}
		item := cfg.Redis[name]
		h, err := openers.Redis(ctx, item)
		if err != nil || h == nil {
			if h != nil {
				_ = h.Close()
			}
			return fail("redis", name)
		}
		r.redis[name] = h
		r.closers = append(r.closers, h.Close)
		if !item.Optional {
			label := "redis/" + name
			if name == bindings.SessionRedis {
				label = "redis"
			}
			r.probes = append(r.probes, probe{name: label, ping: h.Ping})
		}
	}
	return r, nil
}

type probe struct {
	name string
	ping func(context.Context) error
}

func (p probe) Name() string                   { return p.name }
func (p probe) Ping(ctx context.Context) error { return p.ping(ctx) }

func (r *Resources) RequiredProbes() []readiness.Probe {
	return append([]readiness.Probe(nil), r.probes...)
}

// MySQLHandle and RedisHandle are for application assembly only. Business
// modules should receive the narrower clients below via dependency injection.
func (r *Resources) MySQLHandle(name string) (database.Handle, error) {
	if r == nil || r.closed.Load() || r.mysql[name] == nil {
		return nil, fmt.Errorf("MySQL resource unavailable")
	}
	return r.mysql[name], nil
}

func (r *Resources) RedisHandle(name string) (cache.Handle, error) {
	if r == nil || r.closed.Load() || r.redis[name] == nil {
		return nil, fmt.Errorf("Redis resource unavailable")
	}
	return r.redis[name], nil
}

func (r *Resources) MySQL(name string) (sqlx.SqlConn, error) {
	if _, err := r.MySQLHandle(name); err != nil {
		return nil, err
	}
	conn := r.sql[name]
	if conn == nil {
		return nil, fmt.Errorf("MySQL SQL client unavailable")
	}
	return conn, nil
}

// Redis retains native pool and DB selection semantics. go-zero model cache
// remains a separate adapter for supported DB 0 operations.
func (r *Resources) Redis(name string) (*redis.Client, error) {
	h, err := r.RedisHandle(name)
	if err != nil {
		return nil, err
	}
	if h.Client() == nil {
		return nil, fmt.Errorf("Redis client unavailable")
	}
	return h.Client(), nil
}

// Ping probes even optional resources. The caller supplies a bounded context.
func (r *Resources) PingMySQL(ctx context.Context, name string) error {
	h, err := r.MySQLHandle(name)
	if err != nil {
		return err
	}
	return h.Ping(ctx)
}

func (r *Resources) PingRedis(ctx context.Context, name string) error {
	h, err := r.RedisHandle(name)
	if err != nil {
		return err
	}
	return h.Ping(ctx)
}

// Close must run after business consumers stop. Calls are safe and idempotent.
func (r *Resources) Close() error {
	if r == nil {
		return nil
	}
	r.closeOnce.Do(func() {
		r.closed.Store(true)
		for i := len(r.closers) - 1; i >= 0; i-- {
			if err := r.closers[i](); err != nil {
				r.closeErr = errors.Join(r.closeErr, errors.New("resource close failed"))
			}
		}
	})
	return r.closeErr
}
