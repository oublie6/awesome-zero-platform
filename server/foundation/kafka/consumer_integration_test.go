package kafka

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	kafkago "github.com/segmentio/kafka-go"
)

type kafkaFixture struct {
	broker string
	topic  string
	dlq    string
	group  string
	client *kafkago.Client
}

func externalFixture(t *testing.T, partitions int) kafkaFixture {
	t.Helper()
	if os.Getenv("PC_EXTERNAL_TESTS") != "1" {
		t.Skip("external integration disabled")
	}
	broker := os.Getenv("PC_KAFKA_BROKER")
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	f := kafkaFixture{
		broker: broker, topic: "pc-consume-" + suffix, dlq: "pc-dlq-" + suffix, group: "pc-group-" + suffix,
		client: &kafkago.Client{Addr: kafkago.TCP(broker), Timeout: 5 * time.Second},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := f.client.CreateTopics(ctx, &kafkago.CreateTopicsRequest{Topics: []kafkago.TopicConfig{
		{Topic: f.topic, NumPartitions: partitions, ReplicationFactor: 1},
		{Topic: f.dlq, NumPartitions: 1, ReplicationFactor: 1},
	}})
	if err != nil || res == nil || res.Errors[f.topic] != nil || res.Errors[f.dlq] != nil {
		t.Fatal("create disposable topics failed")
	}
	// CreateTopics acknowledges creation before every partition leader is
	// necessarily usable. Probe the actual leader of every source and DLQ
	// partition before returning the fixture.
	for partition := 0; partition < partitions; partition++ {
		conn := f.waitLeader(t, ctx, f.topic, partition)
		_ = conn.Close()
	}
	conn := f.waitLeader(t, ctx, f.dlq, 0)
	_ = conn.Close()
	return f
}

// waitLeader retries only read-only leader discovery and offset probes.
func (f kafkaFixture) waitLeader(t *testing.T, ctx context.Context, topic string, partition int) *kafkago.Conn {
	t.Helper()
	var lastErr error
	for ctx.Err() == nil {
		probe, cancel := context.WithTimeout(ctx, 2*time.Second)
		conn, err := (&kafkago.Dialer{Timeout: 2 * time.Second}).DialLeader(probe, "tcp", f.broker, topic, partition)
		if err == nil {
			deadline, _ := probe.Deadline()
			_ = conn.SetDeadline(deadline)
			_, _, err = conn.ReadOffsets()
			if err == nil && probe.Err() == nil {
				cancel()
				return conn
			}
			_ = conn.Close()
		}
		if err != nil {
			lastErr = err
		}
		cancel()
		if !waitContext(ctx, 100*time.Millisecond) {
			break
		}
	}
	var code kafkago.Error
	if errors.As(lastErr, &code) {
		t.Fatalf("fixture partition %d leader not ready: Kafka code %d", partition, code)
	}
	t.Fatalf("fixture partition %d leader not ready: %T", partition, lastErr)
	return nil
}

func (f kafkaFixture) config() ConsumerConfig {
	return ConsumerConfig{
		Brokers: []string{f.broker}, Topic: f.topic, Group: f.group,
		NetworkTimeout: 5 * time.Second, HandlerTimeout: 3 * time.Second, ShutdownTimeout: 25 * time.Second,
		SessionTimeout: 12 * time.Second, HeartbeatInterval: time.Second, RebalanceTimeout: 12 * time.Second,
		Retry: RetryConfig{MaxAttempts: 2, InitialBackoff: 20 * time.Millisecond, MaxBackoff: 40 * time.Millisecond},
	}
}

func (f kafkaFixture) produce(t *testing.T, partition int, values ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	msgs := make([]kafkago.Message, 0, len(values))
	for _, value := range values {
		msgs = append(msgs, kafkago.Message{Key: []byte("key-" + value), Value: []byte(value), Headers: []kafkago.Header{{Key: "source", Value: []byte("fixture")}}})
	}
	for ctx.Err() == nil {
		conn := f.waitLeader(t, ctx, f.topic, partition)
		deadline, _ := ctx.Deadline()
		if limit := time.Now().Add(5 * time.Second); limit.Before(deadline) {
			deadline = limit
		}
		_ = conn.SetDeadline(deadline)
		if err := conn.SetRequiredAcks(int(kafkago.RequireAll)); err != nil {
			_ = conn.Close()
			t.Fatal(err)
		}
		_, err := conn.WriteMessages(msgs...)
		_ = conn.Close()
		if err == nil {
			return
		}
		// Only retry explicit broker rejections known not to append this
		// batch. A timeout or lost response is ambiguous, so fail instead
		// of duplicating fixture data and weakening downstream assertions.
		if errors.Is(err, kafkago.NotLeaderForPartition) || errors.Is(err, kafkago.LeaderNotAvailable) {
			if waitContext(ctx, 100*time.Millisecond) {
				continue
			}
		}
		var code kafkago.Error
		if errors.As(err, &code) {
			t.Fatalf("produce fixture failed: Kafka code %d", code)
		}
		t.Fatalf("produce fixture failed: %T", err)
	}
	t.Fatal("produce fixture deadline exceeded")
}

func (f kafkaFixture) offset(partition int) int64 {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := f.client.OffsetFetch(ctx, &kafkago.OffsetFetchRequest{GroupID: f.group, Topics: map[string][]int{f.topic: {partition}}})
	if err != nil || res == nil || res.Error != nil {
		return -2
	}
	for _, p := range res.Topics[f.topic] {
		if p.Partition == partition && p.Error == nil {
			return p.CommittedOffset
		}
	}
	return -2
}

func eventually(t *testing.T, description string, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("condition not satisfied: %s", description)
}

func startRealConsumer(t *testing.T, cfg ConsumerConfig, handler Handler) *Consumer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := OpenConsumer(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = c.Run(context.Background(), handler) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := c.Stop(ctx); err != nil {
			t.Error("consumer cleanup incomplete")
		}
	})
	return c
}

func stopRealConsumer(t *testing.T, c *Consumer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.Stop(ctx); err != nil {
		t.Fatal("consumer stop failed")
	}
}

func TestExternalKafkaConsumerGroupReal(t *testing.T) {
	f := externalFixture(t, 3)
	f.produce(t, 0, "first", "poison", "later")
	f.produce(t, 1, "other-one")
	f.produce(t, 2, "other-two")
	cfg := f.config()
	var mu sync.Mutex
	seen := make(map[string]int)
	handle := func(_ context.Context, m Message) error {
		value := string(m.Value)
		mu.Lock()
		seen[value]++
		mu.Unlock()
		if value == "poison" {
			return ErrPermanent
		}
		return nil
	}
	a := startRealConsumer(t, cfg, handle)
	eventually(t, "poison blocks only its partition", 30*time.Second, func() bool {
		return a.Status().Parked == 1 && f.offset(0) == 1 && f.offset(1) == 1 && f.offset(2) == 1
	})
	b := startRealConsumer(t, cfg, handle)
	eventually(t, "two real group members own three partitions", 30*time.Second, func() bool {
		x, y := a.Status(), b.Status()
		return x.Assigned > 0 && y.Assigned > 0 && x.Assigned+y.Assigned == 3 && x.Parked+y.Parked == 1
	})
	if f.offset(0) != 1 {
		t.Fatal("rebalance crossed failed offset")
	}
	mu.Lock()
	later := seen["later"]
	mu.Unlock()
	if later != 0 {
		t.Fatal("later record handled before poison resolved")
	}
	// Close intake of both members before either leaves.
	a.BeginStop()
	b.BeginStop()
	stopRealConsumer(t, a)
	stopRealConsumer(t, b)

	cfg.DeadLetter = DeadLetterConfig{Enabled: true, Topic: f.dlq}
	replayed := make(map[string]int)
	var replayMu sync.Mutex
	c := startRealConsumer(t, cfg, func(_ context.Context, msg Message) error {
		replayMu.Lock()
		replayed[string(msg.Value)]++
		replayMu.Unlock()
		if string(msg.Value) == "poison" {
			return ErrPermanent
		}
		return nil
	})
	eventually(t, "DLQ success advances source offset", 30*time.Second, func() bool { return f.offset(0) == 3 })
	eventually(t, "lag available and empty", 15*time.Second, func() bool {
		s := c.Status()
		return s.Ready && s.LagAvailable && s.Lag == 0
	})
	stopRealConsumer(t, c)
	replayMu.Lock()
	if replayed["first"] != 0 || replayed["other-one"] != 0 || replayed["other-two"] != 0 || replayed["poison"] < 1 || replayed["later"] != 1 {
		t.Errorf("restart did not resume broker offsets: %v", replayed)
	}
	replayMu.Unlock()

	reader := kafkago.NewReader(kafkago.ReaderConfig{Brokers: []string{f.broker}, Topic: f.dlq, Partition: 0, MinBytes: 1, MaxBytes: 1 << 20, MaxWait: 100 * time.Millisecond})
	defer reader.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	msg, err := reader.FetchMessage(ctx)
	if err != nil || string(msg.Key) != "key-poison" || string(msg.Value) != "poison" {
		t.Fatal("dead letter payload mismatch")
	}
	headers := make(map[string]string)
	for _, h := range msg.Headers {
		headers[h.Key] = string(h.Value)
	}
	if headers["source"] != "fixture" || headers["pc-dlq-source-topic"] != f.topic || headers["pc-dlq-source-offset"] != "1" || headers["pc-dlq-source-id"] == "" {
		t.Fatal("dead letter metadata mismatch")
	}
}

func TestExternalKafkaConsumerOffsetReal(t *testing.T) {
	f := externalFixture(t, 1)
	f.produce(t, 0, "old")
	cfg := f.config()
	cfg.OffsetReset = "latest"
	received := make(chan string, 8)
	handler := func(_ context.Context, msg Message) error {
		select {
		case received <- string(msg.Value):
			return nil
		default:
			return ErrPermanent
		}
	}
	c := startRealConsumer(t, cfg, handler)
	eventually(t, "latest member ready", 30*time.Second, func() bool { return c.Status().Ready && c.Status().Assigned == 1 })
	f.produce(t, 0, "new")
	eventually(t, "new offset committed", 20*time.Second, func() bool { return f.offset(0) == 2 })
	stopRealConsumer(t, c)
	if len(received) != 1 || <-received != "new" {
		t.Fatal("latest read existing message")
	}
	cfg.OffsetReset = "earliest"
	c = startRealConsumer(t, cfg, handler)
	f.produce(t, 0, "after-restart")
	eventually(t, "committed position takes precedence", 20*time.Second, func() bool { return f.offset(0) == 3 })
	stopRealConsumer(t, c)
	if len(received) != 1 || <-received != "after-restart" {
		t.Fatal("earliest reset overwrote existing commit")
	}

	probe, err := OpenConsumer(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer probe.Stop(context.Background())
	outOfRange := int64(100)
	conn, err := probe.connectPartition(context.Background(), 0, &outOfRange)
	if conn != nil {
		_ = conn.Close()
	}
	if !errors.Is(err, kafkago.OffsetOutOfRange) || outOfRange != 100 {
		t.Fatal("absolute out-of-range position silently reset")
	}
}

func TestExternalKafkaConsumerAuthReal(t *testing.T) {
	if os.Getenv("PC_EXTERNAL_TESTS") != "1" {
		t.Skip("external integration disabled")
	}
	secureBroker, ca := os.Getenv("PC_KAFKA_SECURE_BROKER"), os.Getenv("PC_KAFKA_CA_FILE")
	if secureBroker == "" || ca == "" {
		t.Fatal("secure Kafka fixture required for external acceptance")
	}
	t.Setenv("PC_CONSUMER_TEST_USER", "pc")
	t.Setenv("PC_CONSUMER_TEST_PASS", "pc-ci-only-password")
	for _, mode := range []string{"PLAIN", "SCRAM-SHA-256", "SCRAM-SHA-512"} {
		t.Run(mode, func(t *testing.T) {
			f := externalFixture(t, 1)
			f.produce(t, 0, "auth-message")
			cfg := f.config()
			cfg.Brokers = []string{secureBroker}
			cfg.Security = ConsumerSecurity{TLS: true, CAFile: ca, SASL: mode, UsernameEnv: "PC_CONSUMER_TEST_USER", PasswordEnv: "PC_CONSUMER_TEST_PASS"}
			cfg.DeadLetter = DeadLetterConfig{Enabled: true, Topic: f.dlq}
			c := startRealConsumer(t, cfg, func(context.Context, Message) error { return ErrPermanent })
			eventually(t, "authenticated group, fetch, DLQ and commit", 30*time.Second, func() bool { return f.offset(0) == 1 })
			stopRealConsumer(t, c)

			t.Setenv("PC_CONSUMER_BAD_PASS", "pc-deliberately-wrong")
			bad := cfg
			bad.Security.PasswordEnv = "PC_CONSUMER_BAD_PASS"
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			wrong, err := OpenConsumer(ctx, bad)
			if wrong != nil {
				_ = wrong.Stop(context.Background())
			}
			if err == nil {
				t.Fatal("wrong Kafka password accepted")
			}
			bad = cfg
			bad.Security.CAFile = ""
			ctx2, cancel2 := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel2()
			untrusted, err := OpenConsumer(ctx2, bad)
			if untrusted != nil {
				_ = untrusted.Stop(context.Background())
			}
			if err == nil {
				t.Fatal("untrusted broker certificate accepted")
			}
		})
	}
}

func TestExternalKafkaConsumerIdleReal(t *testing.T) {
	f := externalFixture(t, 1)
	cfg := ConsumerConfig{Brokers: []string{f.broker}, Topic: f.topic, Group: f.group}
	c, err := OpenConsumer(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		stopRealConsumer(t, c)
		c.DetachMetrics()
	}()
	reg := prometheus.NewRegistry()
	if err := c.AttachMetrics(reg, "test", "idle"); err != nil {
		t.Fatal(err)
	}
	var dials atomic.Int32
	original := c.dialer.DialFunc
	c.dialer.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.Add(1)
		return original(ctx, network, addr)
	}
	go func() { _ = c.Run(context.Background(), func(context.Context, Message) error { return nil }) }()
	eventually(t, "idle consumer ready", 30*time.Second, func() bool { return c.Status().Ready })
	initial := dials.Load()
	for i := 0; i < 60; i++ {
		time.Sleep(100 * time.Millisecond)
		if !c.Status().Ready {
			t.Fatal("healthy idle consumer became unready")
		}
	}
	if c.Status().Recovering != 0 || dials.Load() != initial {
		t.Fatal("healthy idle consumer reconnected")
	}
	if count, err := metricCount(reg, "test_kafka_consumer_events_total", "outcome", "fetch_error"); err != nil || count != 0 {
		t.Fatalf("healthy idle consumer recorded fetch errors: %d, %v", count, err)
	}
	f.produce(t, 0, "first")
	eventually(t, "first message committed after idle", 20*time.Second, func() bool { return f.offset(0) == 1 })
	stopRealConsumer(t, c)
}

func metricCount(reg *prometheus.Registry, family, label, value string) (uint64, error) {
	families, err := reg.Gather()
	if err != nil {
		return 0, err
	}
	for _, f := range families {
		if f.GetName() != family {
			continue
		}
		for _, metric := range f.Metric {
			for _, l := range metric.Label {
				if l.GetName() == label && l.GetValue() == value {
					if metric.Counter != nil {
						return uint64(metric.Counter.GetValue()), nil
					}
					if metric.Histogram != nil {
						return metric.Histogram.GetSampleCount(), nil
					}
				}
			}
		}
	}
	return 0, nil
}

func TestExternalKafkaConsumerRebalanceMetricsReal(t *testing.T) {
	f := externalFixture(t, 2)
	cfg := f.config()
	c, err := OpenConsumer(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		stopRealConsumer(t, c)
		c.DetachMetrics()
	}()
	reg := prometheus.NewRegistry()
	if err := c.AttachMetrics(reg, "test", "rebalance"); err != nil {
		t.Fatal(err)
	}
	handler := func(context.Context, Message) error { return nil }
	go func() { _ = c.Run(context.Background(), handler) }()
	eventually(t, "initial generation ready", 30*time.Second, func() bool {
		s := c.Status()
		return s.Ready && s.Assigned == 2
	})
	counts := func() (uint64, uint64) {
		events, err := metricCount(reg, "test_kafka_consumer_events_total", "outcome", "rebalance")
		if err != nil {
			t.Fatal(err)
		}
		durations, err := metricCount(reg, "test_kafka_consumer_duration_seconds", "stage", "rebalance")
		if err != nil {
			t.Fatal(err)
		}
		return events, durations
	}
	if events, durations := counts(); events != 0 || durations != 0 {
		t.Fatal("initial join counted as rebalance")
	}
	b := startRealConsumer(t, cfg, handler)
	eventually(t, "rebalance observed on second member join", 40*time.Second, func() bool {
		aStatus, bStatus := c.Status(), b.Status()
		events, durations := counts()
		return aStatus.Ready && bStatus.Ready && aStatus.Assigned == 1 && bStatus.Assigned == 1 && events >= 1 && durations >= 1
	})
	beforeEvents, beforeDurations := counts()
	stopRealConsumer(t, b)
	eventually(t, "rebalance observed on member leave", 40*time.Second, func() bool {
		s := c.Status()
		events, durations := counts()
		return s.Ready && s.Assigned == 2 && events > beforeEvents && durations > beforeDurations
	})
}
