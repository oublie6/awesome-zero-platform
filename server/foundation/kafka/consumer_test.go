package kafka

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	kafkago "github.com/segmentio/kafka-go"
)

func unitConsumer(t *testing.T) *Consumer {
	t.Helper()
	c, err := OpenConsumer(context.Background(), ConsumerConfig{
		Brokers: []string{"127.0.0.1:1"}, Topic: "test-topic", Group: "test-group", Optional: true,
		Retry: RetryConfig{MaxAttempts: 2, InitialBackoff: time.Millisecond, MaxBackoff: time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Stop(context.Background()); c.DetachMetrics() })
	return c
}

func TestConsumerConfiguration(t *testing.T) {
	base := ConsumerConfig{Brokers: []string{"localhost:9092"}, Topic: "test", Group: "test", Optional: true}
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		change func(*ConsumerConfig)
	}{
		{"broker", func(c *ConsumerConfig) { c.Brokers = []string{"bad:0"} }},
		{"duplicate", func(c *ConsumerConfig) { c.Brokers = []string{"host:9092", "HOST:9092"} }},
		{"offset", func(c *ConsumerConfig) { c.OffsetReset = "unknown" }},
		{"timeout", func(c *ConsumerConfig) { c.ShutdownTimeout = time.Second }},
		{"capacity", func(c *ConsumerConfig) { c.MaxAssignedPartitions = 1; c.MaxConcurrentHandlers = 2 }},
		{"queue", func(c *ConsumerConfig) { c.ReaderQueueCapacity = 2 }},
		{"retry", func(c *ConsumerConfig) { c.Retry.MaxAttempts = 11 }},
		{"deadletter", func(c *ConsumerConfig) { c.DeadLetter = DeadLetterConfig{Enabled: true, Topic: c.Topic} }},
		{"plaintext SASL", func(c *ConsumerConfig) { c.Security.SASL = "PLAIN" }},
		{"missing secret", func(c *ConsumerConfig) {
			c.Security = ConsumerSecurity{TLS: true, SASL: "PLAIN", UsernameEnv: "PC_KAFKA_MISSING_USER", PasswordEnv: "PC_KAFKA_MISSING_PASS"}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := base
			test.change(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
	t.Setenv("PC_UNIT_KAFKA_USER", "unit-user")
	t.Setenv("PC_UNIT_KAFKA_PASS", "unit-password")
	for _, mode := range []string{"PLAIN", "SCRAM-SHA-256", "SCRAM-SHA-512"} {
		sec := ConsumerSecurity{TLS: true, SASL: mode, UsernameEnv: "PC_UNIT_KAFKA_USER", PasswordEnv: "PC_UNIT_KAFKA_PASS"}
		tlsConfig, mechanism, err := sec.build()
		if err != nil || mechanism.Name() != mode || tlsConfig.InsecureSkipVerify {
			t.Fatalf("invalid secure mechanism: %s", mode)
		}
	}
}

func TestConsumerCommitRetryDoesNotRepeatHandler(t *testing.T) {
	c := unitConsumer(t)
	handled, committed := 0, 0
	msg := kafkago.Message{Value: []byte("original")}
	err := c.processRecord(context.Background(), context.Background(), msg, func(_ context.Context, m Message) error {
		handled++
		m.Value[0] = 'X'
		return nil
	}, func() error {
		committed++
		if committed == 1 {
			return errors.New("response uncertain")
		}
		return nil
	})
	if err != nil || handled != 1 || committed != 2 || string(msg.Value) != "original" {
		t.Fatalf("handler=%d commit=%d err=%v", handled, committed, err)
	}
}

func TestConsumerFailureDoesNotConfirm(t *testing.T) {
	for _, test := range []struct {
		name    string
		handler Handler
		want    int
	}{
		{"retry", func(context.Context, Message) error { return errors.New("private-payload") }, 2},
		{"permanent", func(context.Context, Message) error { return ErrPermanent }, 1},
		{"panic", func(context.Context, Message) error { panic("private-payload") }, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := unitConsumer(t)
			attempts := 0
			err := c.processRecord(context.Background(), context.Background(), kafkago.Message{}, func(ctx context.Context, msg Message) error {
				attempts++
				return test.handler(ctx, msg)
			}, func() error {
				t.Fatal("failed record committed")
				return nil
			})
			if !errors.Is(err, errPark) || attempts != test.want || strings.Contains(err.Error(), "private-payload") {
				t.Fatalf("attempts=%d err=%v", attempts, err)
			}
		})
	}
}

func TestConsumerDrainAndRevocation(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		c := unitConsumer(t)
		active, cancelActive := context.WithCancel(context.Background())
		intake, cancelIntake := context.WithCancel(active)
		entered, release := make(chan struct{}), make(chan struct{})
		done := make(chan error, 1)
		commits := 0
		go func() {
			done <- c.processRecord(active, intake, kafkago.Message{}, func(context.Context, Message) error {
				close(entered)
				<-release
				return nil
			}, func() error {
				commits++
				return nil
			})
		}()
		<-entered
		cancelIntake()
		if revoke {
			cancelActive()
		}
		close(release)
		err := <-done
		cancelActive()
		if revoke {
			if !errors.Is(err, errIntake) || commits != 0 {
				t.Fatalf("revoked handler confirmed: %v, %d", err, commits)
			}
		} else if err != nil || commits != 1 {
			t.Fatalf("cooperative drain did not confirm: %v, %d", err, commits)
		}
	}
}

func TestConsumerMetricsAndStopBeforeRun(t *testing.T) {
	c := unitConsumer(t)
	reg := prometheus.NewRegistry()
	if err := c.AttachMetrics(reg, "test", "consumer"); err != nil {
		t.Fatal(err)
	}
	c.event("received")
	families, err := reg.Gather()
	if err != nil || len(families) < 7 {
		t.Fatalf("metrics unavailable: %v", err)
	}
	if c.Status().Ready {
		t.Fatal("unstarted consumer ready")
	}
	if err := c.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), func(context.Context, Message) error { return nil }); !errors.Is(err, ErrConsumerStoppedBeforeRun) {
		t.Fatalf("closed consumer did not report owner-requested shutdown: %v", err)
	}
	c.DetachMetrics()
	families, err = reg.Gather()
	if err != nil || len(families) != 0 {
		t.Fatal("collector not released")
	}
}

func TestConsumerCommitAdmissionUsesOriginalSignals(t *testing.T) {
	for _, stop := range []string{"force", "generation"} {
		t.Run(stop, func(t *testing.T) {
			c := unitConsumer(t)
			generation, revoke := context.WithCancel(context.Background())
			defer revoke()
			c.mu.Lock()
			c.generationCtx = generation
			c.mu.Unlock()

			// Deliberately leave the derived contexts live, modeling a
			// cancellation callback that has not run yet.
			active, intake := context.Background(), context.Background()
			invalidate := func() {
				if stop == "force" {
					c.forceStop()
				} else {
					revoke()
				}
			}
			err := c.processRecord(active, intake, kafkago.Message{}, func(context.Context, Message) error {
				invalidate()
				return nil
			}, func() error {
				t.Error("commit admitted after original signal invalidated")
				return nil
			})
			if !errors.Is(err, errIntake) || !c.Status().LastSuccess.IsZero() {
				t.Fatalf("invalid commit boundary: %v", err)
			}
		})
	}
}

func TestConsumerCommitGateRechecksForce(t *testing.T) {
	c := unitConsumer(t)
	c.commitGate <- struct{}{}
	entered := make(chan struct{})
	done := make(chan error, 1)
	commits := 0
	go func() {
		done <- c.processRecord(context.Background(), context.Background(), kafkago.Message{}, func(context.Context, Message) error {
			close(entered)
			return nil
		}, func() error {
			commits++
			return errors.New("unexpected commit")
		})
	}()
	<-entered
	c.forceStop()
	<-c.commitGate
	if err := <-done; !errors.Is(err, errIntake) || commits != 0 {
		t.Fatalf("commit gate accepted stopped work: %v", err)
	}
}

func TestConsumerCommitRetryStopsOnForce(t *testing.T) {
	c := unitConsumer(t)
	commits := 0
	err := c.processRecord(context.Background(), context.Background(), kafkago.Message{}, func(context.Context, Message) error {
		return nil
	}, func() error {
		commits++
		c.forceStop()
		return errors.New("response uncertain")
	})
	if commits != 1 || err == nil || !c.Status().LastSuccess.IsZero() {
		t.Fatalf("commit retry crossed stop boundary: %d, %v", commits, err)
	}
}

func TestConsumerReadinessUsesOriginalGeneration(t *testing.T) {
	c := unitConsumer(t)
	generation, revoke := context.WithCancel(context.Background())
	defer revoke()
	c.mu.Lock()
	c.generationCtx = generation
	c.status.State = ConsumerRunning
	c.status.LastGroupOK = time.Now()
	c.status.LagAvailable = true
	c.status.LagSampledAt = time.Now()
	c.mu.Unlock()
	if s := c.Status(); !s.Ready || !s.LagAvailable {
		t.Fatal("valid generation is not ready")
	}
	revoke()
	// The cached status is intentionally unchanged by a supervisor.
	if s := c.Status(); s.Ready || s.LagAvailable {
		t.Fatal("revoked generation still advertised as ready")
	}
	c.mu.Lock()
	c.status.State = ConsumerCreated
	c.generationCtx = nil
	c.mu.Unlock()
}
