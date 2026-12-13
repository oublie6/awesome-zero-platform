package kafka

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	kafkago "github.com/segmentio/kafka-go"
	"github.com/zeromicro/go-queue/kq"
)

// Config defines one named topic-bound producer. Multiple resources may
// point to different Kafka clusters. This initial kq adapter is plaintext.
type Config struct {
	Brokers  []string
	Topic    string
	Timeout  time.Duration `json:",default=5s"`
	Optional bool          `json:",optional"`
}

func (c Config) Validate() error {
	if len(c.Brokers) == 0 || strings.TrimSpace(c.Topic) == "" || c.Timeout <= 0 || c.Timeout > time.Minute {
		return fmt.Errorf("invalid Kafka producer configuration")
	}
	for _, broker := range c.Brokers {
		host, port, err := net.SplitHostPort(broker)
		if err != nil || host == "" || port == "" {
			return fmt.Errorf("invalid Kafka broker address")
		}
	}
	return nil
}

type Producer interface {
	Push(context.Context, string) error
	PushWithKey(context.Context, string, string) error
}

type Client struct {
	cfg      Config
	pusher   *kq.Pusher
	mu       sync.RWMutex
	closed   bool
	closeErr error
}

func Open(ctx context.Context, cfg Config) (*Client, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	c := &Client{cfg: cfg, pusher: kq.NewPusher(cfg.Brokers, cfg.Topic, kq.WithSyncPush())}
	if !cfg.Optional {
		if err := c.Ping(ctx); err != nil {
			_ = c.Close()
			return nil, err
		}
	}
	return c, nil
}

func (c *Client) Ping(ctx context.Context) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed {
		return fmt.Errorf("Kafka producer closed")
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	for _, broker := range c.cfg.Brokers {
		partitions, err := kafkago.LookupPartitions(ctx, "tcp", broker, c.cfg.Topic)
		if err == nil && len(partitions) != 0 {
			return nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	return fmt.Errorf("Kafka topic unavailable")
}

func (c *Client) Push(ctx context.Context, value string) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed {
		return fmt.Errorf("Kafka producer closed")
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	return c.pusher.Push(ctx, value)
}

func (c *Client) PushWithKey(ctx context.Context, key, value string) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed {
		return fmt.Errorf("Kafka producer closed")
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	return c.pusher.PushWithKey(ctx, key, value)
}

func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		c.closeErr = c.pusher.Close()
	}
	return c.closeErr
}
