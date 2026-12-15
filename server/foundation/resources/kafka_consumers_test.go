package resources

import (
	"context"
	"testing"

	"github.com/oublie6/awesome-zero-platform/server/foundation/cache"
	"github.com/oublie6/awesome-zero-platform/server/foundation/database"
	"github.com/oublie6/awesome-zero-platform/server/foundation/kafka"
)

func TestNamedKafkaConsumerBindings(t *testing.T) {
	cfg, bindings := testConfig()
	item := kafka.ConsumerConfig{Brokers: []string{"127.0.0.1:1"}, Topic: "events", Group: "worker", Optional: true}
	cfg.KafkaConsumers = map[string]kafka.ConsumerConfig{"one": item, "two": item}
	if _, err := cfg.Prepare(bindings); err == nil {
		t.Fatal("duplicate consumer subscription accepted")
	}
	delete(cfg.KafkaConsumers, "two")
	prepared, err := cfg.Prepare(bindings)
	if err != nil {
		t.Fatal(err)
	}
	item.Brokers[0] = "other:9092"
	if prepared.KafkaConsumers["one"].Brokers[0] != "127.0.0.1:1" {
		t.Fatal("consumer configuration not copied")
	}
	r, err := Open(context.Background(), prepared, bindings, Openers{
		MySQL: func(context.Context, database.Config) (database.Handle, error) {
			return &testDB{onClose: func() {}}, nil
		},
		Redis: func(context.Context, cache.Config) (cache.Handle, error) {
			return &testRedis{onClose: func() {}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if len(r.RequiredProbes()) != 3 {
		t.Fatal("optional Kafka consumer entered global readiness")
	}
	if err := r.StartConsumers(context.Background(), nil, nil, ""); err == nil {
		t.Fatal("configured but unbound consumer accepted")
	}
	c, err := r.KafkaConsumer("one")
	if err != nil || c.Status().State != kafka.ConsumerCreated {
		t.Fatal("consumer started without complete bindings")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if c.Status().State != kafka.ConsumerStopped {
		t.Fatal("unstarted consumer not stopped")
	}
}
