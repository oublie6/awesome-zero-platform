package cache

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/jsonx"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/mathx"
	"github.com/zeromicro/go-zero/core/syncx"
)

// Preserve the go-zero cache wire format and singleflight behavior. The
// upstream cache node cannot borrow a native pool: its address-keyed global
// manager cannot isolate ACL identities or participate in owner shutdown.
type ownedModelBackend struct {
	client      *redis.Client
	config      ModelConfig
	errNotFound error
	barrier     syncx.SingleFlight
	jitter      mathx.Unstable
}

func newOwnedModelBackend(client *redis.Client, cfg ModelConfig, errNotFound error) *ownedModelBackend {
	return &ownedModelBackend{
		client: client, config: cfg, errNotFound: errNotFound,
		barrier: syncx.NewSingleFlight(), jitter: mathx.NewUnstable(0.05),
	}
}

func (c *ownedModelBackend) IsNotFound(err error) bool {
	return errors.Is(err, c.errNotFound)
}

func (c *ownedModelBackend) DelCtx(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	// Unlike the global cache cleaner, do not conceal a failed invalidation
	// or queue work beyond the lifetime of this client's owner.
	return c.client.Del(ctx, keys...).Err()
}

func (c *ownedModelBackend) TakeCtx(ctx context.Context, value any, key string, loader func(any) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, fresh, err := c.barrier.DoEx(key, func() (any, error) {
		raw, err := c.client.Get(ctx, key).Result()
		switch {
		case err == nil && raw == "*":
			return nil, c.errNotFound
		case err == nil && raw != "":
			if err := jsonx.Unmarshal([]byte(raw), value); err == nil {
				return jsonx.Marshal(value)
			}
			// Corrupted cache entries are invalidated without logging their
			// private keys or contents; reload from the database.
			if err := c.DelCtx(ctx, key); err != nil {
				return nil, err
			}
		case err != nil && !errors.Is(err, redis.Nil):
			// Match go-zero's fail-fast behavior under Redis outage.
			return nil, err
		}
		if err := loader(value); err != nil {
			if c.IsNotFound(err) {
				if err := c.client.Set(ctx, key, "*", c.config.NotFoundTTL).Err(); err != nil {
					logx.WithContext(ctx).Error("model cache negative write failed")
				}
				return nil, c.errNotFound
			}
			return nil, err
		}
		encoded, err := jsonx.Marshal(value)
		if err != nil {
			return nil, err
		}
		expiry := c.jitter.AroundDuration(c.config.TTL)
		if expiry <= 0 {
			expiry = time.Millisecond
		}
		if err := c.client.Set(ctx, key, encoded, expiry).Err(); err != nil {
			logx.WithContext(ctx).Error("model cache write failed")
		}
		return encoded, nil
	})
	if err != nil {
		return err
	}
	if fresh {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return jsonx.Unmarshal(data.([]byte), value)
}
