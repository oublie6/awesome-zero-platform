package resources

import (
	"context"
	"errors"
	"time"

	"github.com/oublie6/awesome-zero-platform/server/foundation/kafka"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/zeromicro/go-zero/core/logx"
)

// KafkaConsumer exposes status/lifecycle only to application composition.
// Business modules should receive the Handler dependencies, not own clients.
func (r *Resources) KafkaConsumer(name string) (*kafka.Consumer, error) {
	if r == nil || r.closed.Load() || r.consumers[name] == nil {
		return nil, errors.New("Kafka consumer unavailable")
	}
	return r.consumers[name], nil
}

// StartConsumers validates the complete explicit binding before any delivery.
// One application owner starts all configured resources exactly once.
func (r *Resources) StartConsumers(ctx context.Context, handlers map[string]kafka.Handler, reg prometheus.Registerer, namespace string) error {
	r.consumerMu.Lock()
	defer r.consumerMu.Unlock()
	if r.closed.Load() || r.consumersStopping || r.consumersStarted {
		return errors.New("Kafka consumer resources already started or stopping")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(handlers) != len(r.consumers) {
		return errors.New("Kafka consumer handler bindings do not match resources")
	}
	names := sortedKeys(r.consumers)
	for _, name := range names {
		if handlers[name] == nil {
			return errors.New("Kafka consumer handler missing")
		}
	}
	for i, name := range names {
		if err := r.consumers[name].AttachMetrics(reg, namespace, name); err != nil {
			for _, previous := range names[:i] {
				r.consumers[previous].DetachMetrics()
			}
			return err
		}
	}
	r.consumersStarted = true
	for _, name := range names {
		c, handler := r.consumers[name], handlers[name]
		go func() {
			if err := c.Run(ctx, handler); err != nil && !errors.Is(err, kafka.ErrConsumerStoppedBeforeRun) {
				logx.Error("Kafka consumer stopped with an error")
			}
		}()
	}
	return nil
}

// StopConsumers closes intake for all resources before waiting on any of
// them. The total wait is bounded by the largest configured drain timeout
// or the caller deadline. An error means dependencies must remain open.
func (r *Resources) StopConsumers(ctx context.Context) error {
	if r == nil {
		return nil
	}
	r.consumerMu.Lock()
	r.consumersStopping = true
	var budget time.Duration
	for _, c := range r.consumers {
		budget = max(budget, c.ShutdownTimeout())
		c.BeginStop()
	}
	r.consumerMu.Unlock()
	if len(r.consumers) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var err error
	for _, name := range sortedKeys(r.consumers) {
		if r.consumers[name].Stop(ctx) != nil {
			err = errors.New("Kafka consumer drain incomplete; dependencies retained")
		}
	}
	return err
}
