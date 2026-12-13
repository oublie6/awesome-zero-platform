package cache

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/jsonx"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/mathx"
	"resenje.org/singleflight"
)

// Borrow the owned pool, preserving the go-zero cache wire format.
type ownedModelBackend struct {
	client      *redis.Client
	config      ModelConfig
	errNotFound error
	barrier     singleflight.Group[string, []byte]
	jitter      mathx.Unstable
}

const modelLoadTimeout = 5 * time.Second

func newOwnedModelBackend(client *redis.Client, cfg ModelConfig, errNotFound error) *ownedModelBackend {
	return &ownedModelBackend{
		client: client, config: cfg, errNotFound: errNotFound,
		jitter: mathx.NewUnstable(0.05),
	}
}

func (c *ownedModelBackend) IsNotFound(err error) bool {
	return errors.Is(err, c.errNotFound)
}

func (c *ownedModelBackend) DelCtx(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	return c.client.Del(ctx, keys...).Err()
}

func (c *ownedModelBackend) TakeCtx(ctx context.Context, value any, key string, loader func(context.Context, any) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	typ := reflect.TypeOf(value)
	if typ == nil || typ.Kind() != reflect.Pointer || reflect.ValueOf(value).IsNil() {
		return fmt.Errorf("model cache destination must be a non-nil pointer")
	}
	// The shared operation owns its result and context. No goroutine can
	// mutate a canceled caller's destination. Every waiter decodes a copy.
	data, _, err := c.barrier.Do(ctx, key, func(shared context.Context) ([]byte, error) {
		work, cancel := context.WithTimeout(shared, modelLoadTimeout)
		defer cancel()
		target := reflect.New(typ.Elem()).Interface()
		raw, err := c.client.Get(work, key).Result()
		switch {
		case err == nil && raw == "*":
			return nil, c.errNotFound
		case err == nil && raw != "":
			if err := jsonx.Unmarshal([]byte(raw), target); err == nil {
				return []byte(raw), nil
			}
			if err := c.DelCtx(work, key); err != nil {
				return nil, err
			}
			target = reflect.New(typ.Elem()).Interface()
		case err != nil && !errors.Is(err, redis.Nil):
			return nil, err
		}
		err = loader(work, target)
		if canceled := work.Err(); canceled != nil {
			return nil, canceled
		}
		if err != nil {
			if c.IsNotFound(err) {
				c.write(work, key, "*", c.config.NotFoundTTL)
				return nil, c.errNotFound
			}
			return nil, err
		}
		encoded, err := jsonx.Marshal(target)
		if err != nil {
			return nil, err
		}
		c.write(work, key, encoded, c.config.TTL)
		return encoded, nil
	})
	if canceled := ctx.Err(); canceled != nil {
		return canceled
	}
	if err != nil {
		return err
	}
	return jsonx.Unmarshal(data, value)
}

func (c *ownedModelBackend) write(ctx context.Context, key string, data any, ttl time.Duration) {
	expiry := c.jitter.AroundDuration(ttl)
	if expiry <= 0 {
		expiry = time.Millisecond
	}
	if err := c.client.Set(ctx, key, data, expiry).Err(); err != nil {
		logx.WithContext(ctx).Error("model cache write failed")
	}
}
