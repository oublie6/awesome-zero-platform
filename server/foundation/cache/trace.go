package cache

import (
	"context"
	"errors"

	"github.com/redis/go-redis/v9"
	zerotrace "github.com/zeromicro/go-zero/core/trace"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type redisTraceHook struct{}
type tracedCommandKey struct{}

// AddTraceHook is safe to compose with adapters using the same borrowed
// client: nested instances suppress duplicate instrumentation per command.
// Call during client construction, before concurrent use.
func AddTraceHook(client *redis.Client) {
	if client != nil {
		client.AddHook(redisTraceHook{})
	}
}

func (redisTraceHook) DialHook(next redis.DialHook) redis.DialHook {
	// Command spans cover dialing on the request path. Do not attach
	// hostnames, credentials or a long-lived connection span.
	return next
}

func (redisTraceHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		// Do not use cmd.String(), Args(), or arbitrary command names.
		name := safeRedisCommand(cmd.Name())
		return traceRedis(ctx, name, func(ctx context.Context) error {
			return next(ctx, cmd)
		})
	}
}

func (redisTraceHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		return traceRedis(ctx, "pipeline", func(ctx context.Context) error {
			return next(ctx, cmds)
		})
	}
}

func safeRedisCommand(name string) string {
	switch name {
	case "get", "set", "setnx", "setex", "del", "unlink", "expire", "pexpire", "ttl", "pttl",
		"mget", "mset", "incr", "incrby", "scan", "watch", "unwatch", "multi", "exec",
		"eval", "evalsha", "publish", "ping", "hget", "hset", "hdel", "exists":
		return name
	default:
		return "command"
	}
}

func traceRedis(ctx context.Context, operation string, fn func(context.Context) error) (err error) {
	if ctx.Value(tracedCommandKey{}) != nil {
		return fn(ctx)
	}
	ctx, span := zerotrace.TracerFromContext(ctx).Start(ctx, "redis."+operation, trace.WithSpanKind(trace.SpanKindClient))
	span.SetAttributes(attribute.String("db.system", "redis"), attribute.String("redis.operation", operation))
	ctx = context.WithValue(ctx, tracedCommandKey{}, true)
	defer func() {
		if err != nil && !errors.Is(err, redis.Nil) {
			span.SetStatus(codes.Error, "Redis operation failed")
			span.RecordError(errors.New("Redis operation failed"))
		}
		span.End()
	}()
	return fn(ctx)
}
