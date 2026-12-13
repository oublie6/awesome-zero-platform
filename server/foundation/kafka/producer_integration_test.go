package kafka

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	kafkago "github.com/segmentio/kafka-go"
)

func TestExternalKafkaReal(t *testing.T) {
	if os.Getenv("PC_EXTERNAL_TESTS") != "1" {
		t.Skip("external integration disabled")
	}
	broker := os.Getenv("PC_KAFKA_BROKER")
	cfg := Config{Brokers: []string{broker}, Topic: "pc-external-test", Timeout: 10 * time.Second}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	key := fmt.Sprintf("pc-%d", time.Now().UnixNano())
	if err := c.PushWithKey(ctx, key, "integration-message"); err != nil {
		t.Fatal(err)
	}
	reader := kafkago.NewReader(kafkago.ReaderConfig{
		Brokers: cfg.Brokers, Topic: cfg.Topic, Partition: 0,
		MinBytes: 1, MaxBytes: 1 << 20, MaxWait: 100 * time.Millisecond,
	})
	defer reader.Close()
	if err := reader.SetOffset(kafkago.FirstOffset); err != nil {
		t.Fatal(err)
	}
	for {
		msg, err := reader.ReadMessage(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if string(msg.Key) == key {
			if string(msg.Value) != "integration-message" {
				t.Fatal("Kafka payload changed")
			}
			return
		}
	}
}
