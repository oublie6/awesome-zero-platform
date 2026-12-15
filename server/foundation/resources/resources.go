package resources

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/oublie6/awesome-zero-platform/server/foundation/cache"
	"github.com/oublie6/awesome-zero-platform/server/foundation/database"
	"github.com/oublie6/awesome-zero-platform/server/foundation/httpclient"
	"github.com/oublie6/awesome-zero-platform/server/foundation/kafka"
	"github.com/oublie6/awesome-zero-platform/server/foundation/nacos"
	"github.com/oublie6/awesome-zero-platform/server/foundation/readiness"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
	"github.com/zeromicro/go-zero/rest/httpc"
)

type Openers struct {
	MySQL func(context.Context, database.Config) (database.Handle, error)
	Redis func(context.Context, cache.Config) (cache.Handle, error)
}

// Resources owns pools for the lifetime of an application. Its maps are
// immutable after construction. Consumers must not close borrowed clients.
type Resources struct {
	mysql             map[string]database.Handle
	sql               map[string]sqlx.SqlConn
	dm                map[string]sqlx.SqlConn
	postgres          map[string]sqlx.SqlConn
	redis             map[string]cache.Handle
	kafka             map[string]*kafka.Client
	consumers         map[string]*kafka.Consumer
	consumerMu        sync.Mutex
	consumersStarted  bool
	consumersStopping bool
	nacos             map[string]*nacos.Client
	http              map[string]*httpclient.Client
	probes            []readiness.Probe
	closers           []func() error
	closed            atomic.Bool
	closeOnce         sync.Once
	closeErr          error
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
		mysql:     make(map[string]database.Handle),
		sql:       make(map[string]sqlx.SqlConn),
		dm:        make(map[string]sqlx.SqlConn),
		postgres:  make(map[string]sqlx.SqlConn),
		redis:     make(map[string]cache.Handle),
		kafka:     make(map[string]*kafka.Client),
		consumers: make(map[string]*kafka.Consumer),
		nacos:     make(map[string]*nacos.Client),
		http:      make(map[string]*httpclient.Client),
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
	for _, name := range sortedKeys(cfg.DM) {
		if ctx.Err() != nil {
			return fail("dm", name)
		}
		item := cfg.DM[name]
		h, err := database.OpenDM(ctx, item)
		if err != nil {
			return fail("dm", name)
		}
		r.dm[name] = h.SqlConn()
		r.closers = append(r.closers, h.Close)
		if !item.Optional {
			r.probes = append(r.probes, probe{name: "dm/" + name, ping: h.Ping})
		}
	}
	for _, name := range sortedKeys(cfg.PostgreSQL) {
		if ctx.Err() != nil {
			return fail("postgresql", name)
		}
		item := cfg.PostgreSQL[name]
		h, err := database.OpenPostgreSQL(ctx, item)
		if err != nil {
			return fail("postgresql", name)
		}
		r.postgres[name] = h.SqlConn()
		r.closers = append(r.closers, h.Close)
		if !item.Optional {
			r.probes = append(r.probes, probe{name: "postgresql/" + name, ping: h.Ping})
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
	for _, name := range sortedKeys(cfg.Kafka) {
		if ctx.Err() != nil {
			return fail("kafka", name)
		}
		item := cfg.Kafka[name]
		h, err := kafka.Open(ctx, item)
		if err != nil {
			return fail("kafka", name)
		}
		r.kafka[name] = h
		r.closers = append(r.closers, h.Close)
		if !item.Optional {
			r.probes = append(r.probes, probe{name: "kafka/" + name, ping: h.Ping})
		}
	}
	for _, name := range sortedKeys(cfg.Nacos) {
		if ctx.Err() != nil {
			return fail("nacos", name)
		}
		item := cfg.Nacos[name]
		h, err := nacos.Open(ctx, item)
		if err != nil {
			return fail("nacos", name)
		}
		r.nacos[name] = h
		r.closers = append(r.closers, h.Close)
		if !item.Optional {
			r.probes = append(r.probes, probe{name: "nacos/" + name, ping: h.Ping})
		}
	}
	for _, name := range sortedKeys(cfg.HTTP) {
		if ctx.Err() != nil {
			return fail("http", name)
		}
		item := cfg.HTTP[name]
		var resolver httpclient.Resolver
		if item.Nacos != "" {
			resolver, err = r.nacos[item.Nacos].NewResolver(nacos.Discovery{
				ServiceName: item.ServiceName, Group: item.Group, Cluster: item.Cluster,
				RefreshInterval: item.RefreshInterval, MaxStaleness: item.MaxStaleness,
			})
			if err != nil {
				return fail("http", name)
			}
		}
		h, err := httpclient.New(name, item, resolver)
		if err != nil {
			if resolver != nil {
				_ = resolver.Close()
			}
			return fail("http", name)
		}
		r.http[name] = h
		r.closers = append(r.closers, h.Close)
		if !item.Optional {
			if err := h.Ping(ctx); err != nil {
				return fail("http", name)
			}
			r.probes = append(r.probes, probe{name: "http/" + name, ping: h.Ping})
		}
	}
	for _, name := range sortedKeys(cfg.KafkaConsumers) {
		if ctx.Err() != nil {
			return fail("kafka-consumer", name)
		}
		item := cfg.KafkaConsumers[name]
		h, err := kafka.OpenConsumer(ctx, item)
		if err != nil {
			return fail("kafka-consumer", name)
		}
		r.consumers[name] = h
		if !item.Optional {
			r.probes = append(r.probes, probe{name: "kafka-consumer/" + name, ping: h.Ready})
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

func (r *Resources) DM(name string) (sqlx.SqlConn, error) {
	if r == nil || r.closed.Load() || r.dm[name] == nil {
		return nil, fmt.Errorf("DM resource unavailable")
	}
	return r.dm[name], nil
}

func (r *Resources) PostgreSQL(name string) (sqlx.SqlConn, error) {
	if r == nil || r.closed.Load() || r.postgres[name] == nil {
		return nil, fmt.Errorf("PostgreSQL resource unavailable")
	}
	return r.postgres[name], nil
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

func (r *Resources) Kafka(name string) (kafka.Producer, error) {
	if r == nil || r.closed.Load() || r.kafka[name] == nil {
		return nil, fmt.Errorf("Kafka producer unavailable")
	}
	return r.kafka[name], nil
}

// Nacos is a borrowed SDK adapter for application assembly and config-center
// initialization. The resource owner closes it after its consumers stop.
func (r *Resources) Nacos(name string) (*nacos.Client, error) {
	if r == nil || r.closed.Load() || r.nacos[name] == nil {
		return nil, fmt.Errorf("Nacos resource unavailable")
	}
	return r.nacos[name], nil
}

func (r *Resources) HTTP(name string) (httpc.Service, error) {
	if r == nil || r.closed.Load() || r.http[name] == nil {
		return nil, fmt.Errorf("HTTP resource unavailable")
	}
	return r.http[name].Service(), nil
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
	if err := r.StopConsumers(context.Background()); err != nil {
		// Do not release a Handler's borrowed dependencies while it is active.
		// A later Close can finish after cooperative cleanup completes.
		return err
	}
	r.closeOnce.Do(func() {
		for _, name := range sortedKeys(r.consumers) {
			r.consumers[name].DetachMetrics()
		}
		r.closed.Store(true)
		for i := len(r.closers) - 1; i >= 0; i-- {
			if err := r.closers[i](); err != nil {
				r.closeErr = errors.Join(r.closeErr, errors.New("resource close failed"))
			}
		}
	})
	return r.closeErr
}
