package kafka

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// The child is invoked only by the owning disposable integration test. It
// deliberately dies after a known business/commit boundary, not in production.
func TestConsumerCrashWorker(t *testing.T) {
	if os.Getenv("PC_KAFKA_CRASH_CHILD") != "1" {
		t.Skip("subprocess fixture")
	}
	f := kafkaFixture{
		broker: os.Getenv("PC_KAFKA_CRASH_BROKER"),
		topic:  os.Getenv("PC_KAFKA_CRASH_TOPIC"),
		group:  os.Getenv("PC_KAFKA_CRASH_GROUP"),
	}
	dir, mode := os.Getenv("PC_KAFKA_CRASH_DIR"), os.Getenv("PC_KAFKA_CRASH_MODE")
	cfg := f.config()
	// Handler is cooperative with group cancellation but stays blocked until
	// the parent kills the process in the unconfirmed case.
	cfg.HandlerTimeout = 30 * time.Second
	cfg.ShutdownTimeout = 45 * time.Second
	c, err := OpenConsumer(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	err = c.Run(context.Background(), func(ctx context.Context, m Message) error {
		if string(m.Value) != "first" {
			return ErrPermanent
		}
		if err := persistFixtureEffect(filepath.Join(dir, "effect"), m.Value); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "entered"), []byte("1"), 0600); err != nil {
			return err
		}
		if mode == "after-commit" {
			return nil
		}
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
}

func persistFixtureEffect(path string, value []byte) error {
	// O_EXCL models an idempotency identity for the isolated one-record
	// fixture. The effect is synchronized before the handler acknowledges.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		existing, readErr := os.ReadFile(path)
		if readErr != nil || string(existing) != string(value) {
			return errors.New("fixture identity conflict")
		}
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(value); err != nil {
		return err
	}
	return f.Sync()
}

func TestExternalKafkaConsumerCrashReal(t *testing.T) {
	for _, mode := range []string{"before-commit", "after-commit"} {
		t.Run(mode, func(t *testing.T) {
			f := externalFixture(t, 1)
			f.produce(t, 0, "first")
			dir := t.TempDir()
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, "-test.run=^TestConsumerCrashWorker$", "-test.timeout=55s")
			cmd.Env = append(os.Environ(),
				"PC_KAFKA_CRASH_CHILD=1",
				"PC_KAFKA_CRASH_BROKER="+f.broker,
				"PC_KAFKA_CRASH_TOPIC="+f.topic,
				"PC_KAFKA_CRASH_GROUP="+f.group,
				"PC_KAFKA_CRASH_DIR="+dir,
				"PC_KAFKA_CRASH_MODE="+mode,
			)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			exited := make(chan struct{})
			go func() {
				_ = cmd.Wait()
				close(exited)
			}()
			defer func() {
				_ = cmd.Process.Kill()
				<-exited
			}()
			eventually(t, "durable business effect", 20*time.Second, func() bool {
				_, err := os.Stat(filepath.Join(dir, "entered"))
				return err == nil
			})
			expected := int64(-1)
			if mode == "after-commit" {
				expected = 1
			}
			eventually(t, "known broker offset before kill", 15*time.Second, func() bool {
				return f.offset(0) == expected
			})
			if err := cmd.Process.Kill(); err != nil {
				t.Fatal("fixture exited before requested process kill")
			}
			<-exited
			f.produce(t, 0, "second")
			var first, second atomic.Int32
			c := startRealConsumer(t, f.config(), func(_ context.Context, m Message) error {
				switch string(m.Value) {
				case "first":
					first.Add(1)
					return persistFixtureEffect(filepath.Join(dir, "effect"), m.Value)
				case "second":
					second.Add(1)
					return nil
				default:
					return ErrPermanent
				}
			})
			eventually(t, "resume after actual process death", 45*time.Second, func() bool { return f.offset(0) == 2 })
			stopRealConsumer(t, c)
			want := int32(1)
			if mode == "after-commit" {
				want = 0
			}
			effect, err := os.ReadFile(filepath.Join(dir, "effect"))
			if err != nil || string(effect) != "first" || first.Load() != want || second.Load() != 1 {
				t.Fatalf("wrong replay boundary: first=%d second=%d", first.Load(), second.Load())
			}
		})
	}
}

func TestExternalKafkaConsumerDrainReal(t *testing.T) {
	for _, forced := range []bool{false, true} {
		name := "graceful"
		if forced {
			name = "forced"
		}
		t.Run(name, func(t *testing.T) {
			f := externalFixture(t, 1)
			f.produce(t, 0, "first", "second")
			entered, release := make(chan struct{}), make(chan struct{})
			var released atomic.Bool
			var calls atomic.Int32
			releaseHandler := func() {
				if released.CompareAndSwap(false, true) {
					close(release)
				}
			}
			c := startRealConsumer(t, f.config(), func(context.Context, Message) error {
				if calls.Add(1) == 1 {
					close(entered)
					<-release
				}
				return nil
			})
			defer releaseHandler()
			select {
			case <-entered:
			case <-time.After(20 * time.Second):
				t.Fatal("handler not reached")
			}
			c.BeginStop()
			if forced {
				ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
				err := c.Stop(ctx)
				cancel()
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatal("non-cooperative handler reported stopped")
				}
				select {
				case <-c.Done():
					t.Fatal("resources closed while handler active")
				default:
				}
			}
			releaseHandler()
			stopRealConsumer(t, c)
			expected := int64(1)
			if forced {
				expected = -1
			}
			eventually(t, "broker drain boundary", 10*time.Second, func() bool { return f.offset(0) == expected })
			if calls.Load() != 1 || (forced && !c.Status().LastSuccess.IsZero()) {
				t.Fatal("drain dispatched or confirmed work after its boundary")
			}
			var first, second atomic.Int32
			restarted := startRealConsumer(t, f.config(), func(_ context.Context, m Message) error {
				switch string(m.Value) {
				case "first":
					first.Add(1)
				case "second":
					second.Add(1)
				default:
					return ErrPermanent
				}
				return nil
			})
			eventually(t, "restart resumes at broker drain boundary", 30*time.Second, func() bool { return f.offset(0) == 2 })
			stopRealConsumer(t, restarted)
			wantFirst := int32(0)
			if forced {
				wantFirst = 1
			}
			if first.Load() != wantFirst || second.Load() != 1 {
				t.Fatalf("wrong drain replay: first=%d second=%d", first.Load(), second.Load())
			}
		})
	}
}
