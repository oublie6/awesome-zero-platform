package kafka

import (
	"context"
	"crypto/x509"
	"errors"
	"sync"
	"time"

	kafkago "github.com/segmentio/kafka-go"
)

type Header struct {
	Key   string
	Value []byte
}

type Message struct {
	Topic      string
	Partition  int
	Offset     int64
	Key, Value []byte
	Headers    []Header
	Time       time.Time
}

type Handler func(context.Context, Message) error

// ErrPermanent may be wrapped by a Handler to skip further business attempts.
var ErrPermanent = errors.New("permanent Kafka handler failure")

// ErrConsumerStoppedBeforeRun distinguishes an owner-requested shutdown
// before the scheduled Run starts from a genuine Run failure.
var ErrConsumerStoppedBeforeRun = errors.New("Kafka consumer stopped before run")

type ConsumerState string

const (
	ConsumerCreated  ConsumerState = "created"
	ConsumerJoining  ConsumerState = "joining"
	ConsumerRunning  ConsumerState = "running"
	ConsumerDraining ConsumerState = "draining"
	ConsumerStopped  ConsumerState = "stopped"
	ConsumerFailed   ConsumerState = "failed"
)

type ConsumerStatus struct {
	State        ConsumerState
	Assigned     int
	InFlight     int
	Parked       int
	Recovering   int
	Ready        bool
	LastGroupOK  time.Time
	LastSuccess  time.Time
	Lag          int64
	LagAvailable bool
	LagSampledAt time.Time
}

type Consumer struct {
	cfg       ConsumerConfig
	dialer    *kafkago.Dialer
	transport *kafkago.Transport
	client    *kafkago.Client
	writer    *kafkago.Writer

	intake      context.Context
	stopIntake  context.CancelFunc
	force       context.Context
	forceCancel context.CancelFunc
	done        chan struct{}
	slots       chan struct{}
	commitGate  chan struct{}

	mu             sync.Mutex
	started        bool
	stopping       bool
	timer          *time.Timer
	generationCtx  context.Context
	rebalanceSince time.Time
	status         ConsumerStatus
	runErr         error
	metrics        *consumerMetrics
}

func OpenConsumer(ctx context.Context, cfg ConsumerConfig) (*Consumer, error) {
	cfg = cfg.Prepare()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	intake, stopIntake := context.WithCancel(context.Background())
	force, forceCancel := context.WithCancel(context.Background())
	dialer, transport, err := cfg.clients(force)
	if err != nil {
		stopIntake()
		forceCancel()
		return nil, err
	}
	c := &Consumer{
		cfg: cfg, dialer: dialer, transport: transport,
		client: &kafkago.Client{Addr: kafkago.TCP(cfg.Brokers...), Transport: transport, Timeout: cfg.NetworkTimeout},
		intake: intake, stopIntake: stopIntake, force: force, forceCancel: forceCancel,
		done: make(chan struct{}), slots: make(chan struct{}, cfg.MaxConcurrentHandlers),
		commitGate: make(chan struct{}, 1),
		status:     ConsumerStatus{State: ConsumerCreated},
	}
	if cfg.DeadLetter.Enabled {
		c.writer = &kafkago.Writer{
			Addr: kafkago.TCP(cfg.Brokers...), Topic: cfg.DeadLetter.Topic,
			Transport: transport, RequiredAcks: kafkago.RequireAll,
			MaxAttempts: 1, BatchSize: 1, BatchBytes: int64(cfg.FetchMaxBytes) + 4096,
			ReadTimeout: cfg.NetworkTimeout, WriteTimeout: cfg.NetworkTimeout,
		}
	}
	if !cfg.Optional {
		if err := c.Ping(ctx); err != nil {
			_ = c.Stop(context.Background())
			return nil, err
		}
	}
	return c, nil
}

func (c *Consumer) Ping(ctx context.Context) error {
	if c.force.Err() != nil {
		return errors.New("Kafka consumer closed")
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.NetworkTimeout)
	defer cancel()
	topics := []string{c.cfg.Topic}
	if c.cfg.DeadLetter.Enabled {
		topics = append(topics, c.cfg.DeadLetter.Topic)
	}
	response, err := c.client.Metadata(ctx, &kafkago.MetadataRequest{Topics: topics})
	if err != nil || response == nil {
		return errors.New("Kafka consumer metadata unavailable")
	}
	for _, name := range topics {
		found := false
		for _, topic := range response.Topics {
			if topic.Name == name && topic.Error == nil && len(topic.Partitions) > 0 {
				found = true
				for _, partition := range topic.Partitions {
					if partition.Error != nil || partition.Leader.Host == "" {
						found = false
					}
				}
			}
		}
		if !found {
			return errors.New("Kafka consumer topic unavailable")
		}
	}
	return nil
}

func (c *Consumer) Status() ConsumerStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.status
	freshness := 2*max(5*time.Second, c.cfg.NetworkTimeout) + 2*c.cfg.NetworkTimeout
	generationValid := c.generationCtx != nil && c.generationCtx.Err() == nil && c.force.Err() == nil
	s.Ready = s.State == ConsumerRunning && generationValid && s.Parked == 0 && s.Recovering == 0 &&
		!s.LastGroupOK.IsZero() && time.Since(s.LastGroupOK) <= freshness
	s.LagAvailable = s.State == ConsumerRunning && generationValid && s.LagAvailable &&
		time.Since(s.LagSampledAt) <= freshness
	return s
}

func (c *Consumer) Ready(context.Context) error {
	if !c.Status().Ready {
		return errors.New("Kafka consumer not ready")
	}
	return nil
}

func (c *Consumer) Done() <-chan struct{} { return c.done }

// BeginStop immediately closes the intake gate. Existing cooperative
// handlers retain their generation context until drain expires.
func (c *Consumer) BeginStop() {
	c.mu.Lock()
	if c.stopping || c.status.State == ConsumerStopped || c.status.State == ConsumerFailed {
		c.mu.Unlock()
		return
	}
	c.stopping = true
	c.status.State = ConsumerDraining
	started := c.started
	if started {
		c.timer = time.AfterFunc(c.cfg.ShutdownTimeout, c.forceStop)
	}
	c.stopIntake()
	c.mu.Unlock()
	if !started {
		c.finish(nil)
	}
}

func (c *Consumer) Stop(ctx context.Context) error {
	c.BeginStop()
	select {
	case <-c.done:
		return nil
	default:
	}
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		c.forceStop()
		return ctx.Err()
	}
}

// forceStop and commit admission share mu. Cancellation never waits for
// an already admitted SDK call, whose result may still be uncertain.
func (c *Consumer) forceStop() {
	c.mu.Lock()
	c.forceCancel()
	c.mu.Unlock()
}

// activeAllowedLocked reads the original generation and force signals, not
// only their asynchronously canceled descendants. mu must be held.
func (c *Consumer) activeAllowedLocked(active context.Context) bool {
	return active.Err() == nil && c.force.Err() == nil &&
		(c.generationCtx == nil || c.generationCtx.Err() == nil)
}

func (c *Consumer) activeAllowed(active context.Context) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.activeAllowedLocked(active)
}

func (c *Consumer) ShutdownTimeout() time.Duration { return c.cfg.ShutdownTimeout }

func (c *Consumer) finish(err error) {
	c.stopIntake()
	c.forceStop()
	if c.writer != nil {
		_ = c.writer.Close()
	}
	c.transport.CloseIdleConnections()
	c.mu.Lock()
	if c.timer != nil {
		c.timer.Stop()
	}
	c.runErr = err
	c.status.State = ConsumerStopped
	if err != nil {
		c.status.State = ConsumerFailed
	}
	c.generationCtx = nil
	c.status.Assigned = 0
	c.status.InFlight = 0
	c.status.Parked = 0
	c.status.Recovering = 0
	c.status.LagAvailable = false
	close(c.done)
	c.mu.Unlock()
}

// Run is single-use. The application owns the lifetime of the Handler and
// must not release its dependencies until Done is closed.
func (c *Consumer) Run(ctx context.Context, handler Handler) (runErr error) {
	if handler == nil {
		return errors.New("Kafka consumer handler missing")
	}
	c.mu.Lock()
	if c.stopping && !c.started {
		c.mu.Unlock()
		return ErrConsumerStoppedBeforeRun
	}
	if c.started || c.stopping || c.status.State != ConsumerCreated {
		c.mu.Unlock()
		return errors.New("Kafka consumer already started or closed")
	}
	c.started = true
	c.status.State = ConsumerJoining
	c.mu.Unlock()
	defer func() { c.finish(runErr) }()
	stop := context.AfterFunc(ctx, c.BeginStop)
	defer stop()

	startOffset := int64(kafkago.FirstOffset)
	if c.cfg.OffsetReset == "latest" {
		startOffset = kafkago.LastOffset
	}
	group, err := kafkago.NewConsumerGroup(kafkago.ConsumerGroupConfig{
		ID: c.cfg.Group, Brokers: c.cfg.Brokers, Topics: []string{c.cfg.Topic},
		Dialer: c.dialer, StartOffset: startOffset,
		HeartbeatInterval: c.cfg.HeartbeatInterval, SessionTimeout: c.cfg.SessionTimeout,
		RebalanceTimeout: c.cfg.RebalanceTimeout, Timeout: c.cfg.NetworkTimeout,
		WatchPartitionChanges: true, JoinGroupBackoff: c.cfg.Retry.InitialBackoff,
	})
	if err != nil {
		return errors.New("Kafka consumer group initialization failed")
	}
	defer group.Close()

	var previous <-chan struct{}
	defer func() {
		if previous != nil {
			<-previous
		}
	}()
	for {
		generation, err := group.Next(c.intake)
		if previous != nil {
			<-previous
			previous = nil
		}
		if c.intake.Err() != nil {
			c.mu.Lock()
			err := c.runErr
			c.mu.Unlock()
			return err
		}
		if err != nil {
			c.event("group_error")
			if permanentKafka(err) || errors.Is(err, kafkago.ErrGroupClosed) {
				return errors.New("Kafka consumer group permanently unavailable")
			}
			if !waitContext(c.intake, c.cfg.Retry.InitialBackoff) {
				return nil
			}
			continue
		}
		done := make(chan struct{})
		previous = done
		generation.Start(func(genCtx context.Context) {
			defer close(done)
			c.serveGeneration(genCtx, generation, handler)
		})
	}
}

func permanentKafka(err error) bool {
	var unknownCA x509.UnknownAuthorityError
	var wrongHost x509.HostnameError
	var invalidCert x509.CertificateInvalidError
	if errors.As(err, &unknownCA) || errors.As(err, &wrongHost) || errors.As(err, &invalidCert) {
		return true
	}
	for _, code := range []kafkago.Error{
		kafkago.SASLAuthenticationFailed, kafkago.UnsupportedSASLMechanism,
		kafkago.TopicAuthorizationFailed, kafkago.GroupAuthorizationFailed,
		kafkago.ClusterAuthorizationFailed, kafkago.InvalidGroupId,
		kafkago.InvalidTopic, kafkago.InvalidSessionTimeout,
	} {
		if errors.Is(err, code) {
			return true
		}
	}
	return false
}

func waitContext(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}

func (c *Consumer) fail(err error) {
	c.mu.Lock()
	c.runErr = err
	c.mu.Unlock()
	c.BeginStop()
}
