package kafka

import (
	"errors"
	"math"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

type consumerMetrics struct {
	events     *prometheus.CounterVec
	durations  *prometheus.HistogramVec
	reg        prometheus.Registerer
	collectors []prometheus.Collector
}

func (c *Consumer) AttachMetrics(reg prometheus.Registerer, namespace, name string) error {
	if reg == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.started || c.stopping || c.metrics != nil {
		return errors.New("Kafka consumer metrics already attached or started")
	}
	labels := prometheus.Labels{"resource": name}
	metrics := &consumerMetrics{
		reg: reg,
		events: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Name: "kafka_consumer_events_total", Help: "Kafka consumer events by fixed outcome.",
			ConstLabels: labels,
		}, []string{"outcome"}),
		durations: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace, Name: "kafka_consumer_duration_seconds", Help: "Kafka consumer processing, commit and rebalance durations.",
			ConstLabels: labels, Buckets: prometheus.DefBuckets,
		}, []string{"stage"}),
	}
	metrics.collectors = []prometheus.Collector{metrics.events, metrics.durations}
	for _, gauge := range []struct {
		name  string
		help  string
		value func(ConsumerStatus) float64
	}{
		{"assigned", "Assigned partitions.", func(s ConsumerStatus) float64 { return float64(s.Assigned) }},
		{"inflight", "Active business handlers.", func(s ConsumerStatus) float64 { return float64(s.InFlight) }},
		{"parked", "Parked partitions.", func(s ConsumerStatus) float64 { return float64(s.Parked) }},
		{"recovering", "Partitions recovering network connectivity.", func(s ConsumerStatus) float64 { return float64(s.Recovering) }},
		{"ready", "Consumer readiness.", func(s ConsumerStatus) float64 { return metricBool(s.Ready) }},
		{"lag_available", "Whether assigned-partition committed lag is known.", func(s ConsumerStatus) float64 { return metricBool(s.LagAvailable) }},
		{"lag", "Assigned-partition committed lag, NaN if unknown.", lagMetric},
		{"last_success_timestamp_seconds", "Last confirmed source commit time.", func(s ConsumerStatus) float64 {
			if s.LastSuccess.IsZero() {
				return 0
			}
			return float64(s.LastSuccess.Unix())
		}},
	} {
		metrics.collectors = append(metrics.collectors, prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Namespace: namespace, Name: "kafka_consumer_" + gauge.name, Help: gauge.help, ConstLabels: labels,
		}, func() float64 { return gauge.value(c.Status()) }))
	}
	for i, collector := range metrics.collectors {
		if err := reg.Register(collector); err != nil {
			for _, registered := range metrics.collectors[:i] {
				reg.Unregister(registered)
			}
			return errors.New("register Kafka consumer metrics failed")
		}
	}
	c.metrics = metrics
	return nil
}

func (c *Consumer) DetachMetrics() {
	// Called only after Done by the resource owner; the pointer remains
	// immutable for the entire Run lifetime.
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.started && c.status.State != ConsumerStopped && c.status.State != ConsumerFailed {
		return
	}
	if c.metrics != nil {
		for _, collector := range c.metrics.collectors {
			c.metrics.reg.Unregister(collector)
		}
		c.metrics = nil
	}
}

func metricBool(v bool) float64 {
	if v {
		return 1
	}
	return 0
}

func (c *Consumer) event(outcome string) {
	if c.metrics != nil {
		c.metrics.events.WithLabelValues(outcome).Inc()
	}
}

func (c *Consumer) observe(stage string, duration time.Duration) {
	if c.metrics != nil {
		c.metrics.durations.WithLabelValues(stage).Observe(duration.Seconds())
	}
}

func lagMetric(s ConsumerStatus) float64 {
	if !s.LagAvailable {
		return math.NaN()
	}
	return float64(s.Lag)
}
