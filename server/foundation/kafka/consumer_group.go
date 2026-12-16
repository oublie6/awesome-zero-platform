package kafka

import (
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"sync"
	"time"

	kafkago "github.com/segmentio/kafka-go"
	"github.com/zeromicro/go-zero/core/logx"
)

var (
	errPark     = errors.New("Kafka partition parked")
	errIntake   = errors.New("Kafka intake stopped")
	errOversize = errors.New("Kafka message exceeds configured limit")
)

func (c *Consumer) serveGeneration(genCtx context.Context, g *kafkago.Generation, handler Handler) {
	if genCtx.Err() != nil || c.intake.Err() != nil {
		return
	}
	assignments := g.Assignments[c.cfg.Topic]
	if len(assignments) > c.cfg.MaxAssignedPartitions {
		c.fail(errors.New("Kafka assignment exceeds configured capacity"))
		return
	}
	active, cancel := context.WithCancel(genCtx)
	defer cancel()
	stopForce := context.AfterFunc(c.force, cancel)
	defer stopForce()
	intake, cancelIntake := context.WithCancel(active)
	defer cancelIntake()
	stopIntake := context.AfterFunc(c.intake, cancelIntake)
	defer stopIntake()

	c.mu.Lock()
	if c.stopping || genCtx.Err() != nil {
		c.mu.Unlock()
		return
	}
	c.generationCtx = genCtx
	rebalanceSince := c.rebalanceSince
	c.rebalanceSince = time.Time{}
	c.status.State = ConsumerRunning
	c.status.Assigned = len(assignments)
	c.status.Recovering = len(assignments)
	c.status.LastGroupOK = time.Time{}
	c.status.LagAvailable = false
	c.mu.Unlock()
	c.event("generation")
	if !rebalanceSince.IsZero() {
		c.observe("rebalance", time.Since(rebalanceSince))
	}
	defer func() {
		c.mu.Lock()
		c.generationCtx = nil
		c.status.Assigned, c.status.Recovering, c.status.Parked = 0, 0, 0
		c.status.LagAvailable = false
		c.status.LastGroupOK = time.Time{}
		if !c.stopping {
			c.status.State = ConsumerJoining
		}
		c.mu.Unlock()
	}()

	var workers sync.WaitGroup
	for _, assignment := range assignments {
		workers.Add(1)
		go func(a kafkago.PartitionAssignment) {
			defer workers.Done()
			c.partitionLoop(active, intake, g, a, handler)
		}(assignment)
	}
	// Even members with zero partitions must remain in the generation.
	sampleDone := make(chan struct{})
	go func() {
		defer close(sampleDone)
		c.sampleLoop(intake, g, assignments)
	}()
	<-intake.Done()
	c.mu.Lock()
	c.status.LastGroupOK = time.Time{}
	c.status.LagAvailable = false
	rebalancing := !c.stopping && genCtx.Err() != nil
	if !c.stopping {
		c.status.State = ConsumerJoining
		if rebalancing {
			c.rebalanceSince = time.Now()
		}
	}
	c.mu.Unlock()
	if rebalancing {
		c.event("rebalance")
	}
	workers.Wait()
	<-sampleDone
}

func (c *Consumer) partitionLoop(active, intake context.Context, g *kafkago.Generation, a kafkago.PartitionAssignment, handler Handler) {
	next := a.Offset
	recovering := true
	setRecovering := func(value bool) {
		if recovering == value {
			return
		}
		c.mu.Lock()
		if value {
			c.status.Recovering++
		} else {
			c.status.Recovering--
		}
		c.mu.Unlock()
		recovering = value
	}
	defer setRecovering(false)
	for intake.Err() == nil {
		setRecovering(true)
		conn, err := c.connectPartition(intake, a.ID, &next)
		if err == nil {
			setRecovering(false)
			err = c.consumeConnection(active, intake, g, conn, &next, handler)
		}
		if intake.Err() != nil || errors.Is(err, errIntake) {
			return
		}
		if permanentKafka(err) {
			c.fail(errors.New("Kafka partition authorization or configuration failed"))
			return
		}
		if errors.Is(err, errPark) || errors.Is(err, kafkago.OffsetOutOfRange) || errors.Is(err, errOversize) {
			setRecovering(false)
			c.event("parked")
			c.mu.Lock()
			c.status.Parked++
			c.mu.Unlock()
			logx.Error("Kafka consumer partition parked; unconfirmed offset retained")
			<-intake.Done()
			return
		}
		setRecovering(true)
		c.event("fetch_error")
		if !waitContext(intake, c.cfg.Retry.InitialBackoff) {
			return
		}
	}
}

// Do not use Reader.SetOffset: pinned Reader.initialize silently clamps an
// absolute offset below the log start. Conn fetches the exact requested
// position, and broker OffsetOutOfRange parks the partition.
func (c *Consumer) connectPartition(ctx context.Context, partition int, next *int64) (*kafkago.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.NetworkTimeout)
	defer cancel()
	var lastErr error
	for _, broker := range c.cfg.Brokers {
		conn, err := c.dialer.DialLeader(ctx, "tcp", broker, c.cfg.Topic, partition)
		if err != nil {
			lastErr = err
			if permanentKafka(err) || ctx.Err() != nil {
				break
			}
			continue
		}
		deadline, _ := ctx.Deadline()
		_ = conn.SetDeadline(deadline)
		stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
		first, last, err := conn.ReadOffsets()
		if err == nil {
			switch *next {
			case kafkago.FirstOffset:
				*next = first
			case kafkago.LastOffset:
				*next = last
			}
			if *next < first || *next > last {
				err = kafkago.OffsetOutOfRange
			} else {
				_, err = conn.Seek(*next, kafkago.SeekAbsolute|kafkago.SeekDontCheck)
			}
		}
		stopped := stop()
		if err == nil && stopped && ctx.Err() == nil {
			return conn, nil
		}
		_ = conn.Close()
		if err != nil {
			return nil, err
		}
		return nil, context.DeadlineExceeded
	}
	if lastErr == nil {
		lastErr = errors.New("Kafka broker unavailable")
	}
	return nil, lastErr
}

func (c *Consumer) consumeConnection(active, intake context.Context, g *kafkago.Generation, conn *kafkago.Conn, next *int64, handler Handler) error {
	defer conn.Close()
	stop := context.AfterFunc(intake, func() { _ = conn.Close() })
	defer stop()
	for intake.Err() == nil {
		// Re-anchor every fetch to our own confirmed/local cursor. A discarded
		// batch must never move the next fetch past an unprocessed record.
		if _, err := conn.Seek(*next, kafkago.SeekAbsolute|kafkago.SeekDontCheck); err != nil {
			return err
		}
		_ = conn.SetDeadline(time.Now().Add(c.cfg.NetworkTimeout))
		batch := conn.ReadBatchWith(kafkago.ReadBatchConfig{
			MinBytes: 1, MaxBytes: c.cfg.FetchMaxBytes,
			MaxWait: min(500*time.Millisecond, c.cfg.NetworkTimeout/2),
		})
		// kafka-go v0.4.47 returns RequestTimedOut from an initially
		// valid empty message set when the fetch position equals the
		// high-water mark. Unlike a socket/protocol failure, this has a
		// valid response and neither consumes nor advances any record.
		emptyAtEnd := batch.Err() == nil && batch.HighWaterMark() == *next
		err := c.consumeBatch(active, intake, g, batch, next, handler)
		if emptyAtEnd && errors.Is(err, kafkago.RequestTimedOut) && batch.Offset() == *next {
			if closeErr := batch.Close(); closeErr != nil && !errors.Is(closeErr, kafkago.RequestTimedOut) {
				return closeErr
			}
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			// Do not drain an abandoned response after a poison or stop.
			_ = conn.Close()
			_ = batch.Close()
			return err
		}
		cursor := batch.Offset()
		if err := batch.Close(); err != nil {
			return err
		}
		// On clean EOF only, SDK may advance across compacted-away tail
		// records. This is local fetch position, not a broker commit.
		if cursor > *next {
			*next = cursor
		}
	}
	return errIntake
}

func (c *Consumer) consumeBatch(active, intake context.Context, g *kafkago.Generation, batch *kafkago.Batch, next *int64, handler Handler) error {
	for intake.Err() == nil {
		msg, err := batch.ReadMessage()
		if err != nil {
			return err
		}
		if msg.Offset < *next {
			return errPark
		}
		if !messageWithinLimit(msg, c.cfg.FetchMaxBytes) {
			return errOversize
		}
		c.event("received")
		if err := c.processRecord(active, intake, msg, handler, func() error {
			return g.CommitOffsets(map[string]map[int]int64{
				msg.Topic: {msg.Partition: msg.Offset + 1},
			})
		}); err != nil {
			return err
		}
		*next = msg.Offset + 1
	}
	return errIntake
}

func (c *Consumer) processRecord(active, intake context.Context, msg kafkago.Message, handler Handler, commit func() error) error {
	var handlerErr error
	attempts := 0
	for attempts < c.cfg.Retry.MaxAttempts {
		if intake.Err() != nil || c.intake.Err() != nil || !c.activeAllowed(active) {
			return errIntake
		}
		select {
		case <-intake.Done():
			return errIntake
		case c.slots <- struct{}{}:
		}
		// Admission linearizes with BeginStop under the same short lock.
		c.mu.Lock()
		if c.stopping || intake.Err() != nil || !c.activeAllowedLocked(active) {
			c.mu.Unlock()
			<-c.slots
			return errIntake
		}
		c.status.InFlight++
		c.mu.Unlock()
		attempts++
		started := time.Now()
		handlerErr = c.handle(active, msg, handler)
		c.observe("handler", time.Since(started))
		c.mu.Lock()
		c.status.InFlight--
		c.mu.Unlock()
		<-c.slots
		if !c.activeAllowed(active) {
			return errIntake
		}
		if handlerErr == nil {
			c.event("processed")
			break
		}
		c.event("handler_error")
		if intake.Err() != nil || c.intake.Err() != nil {
			return errIntake
		}
		if errors.Is(handlerErr, ErrPermanent) || attempts == c.cfg.Retry.MaxAttempts {
			break
		}
		c.event("retry")
		if !waitContext(intake, c.backoff(attempts)) {
			return errIntake
		}
	}
	if handlerErr != nil {
		if !c.activeAllowed(active) || intake.Err() != nil || c.intake.Err() != nil {
			return errIntake
		}
		if c.writer == nil || c.writeDeadLetter(active, msg, attempts) != nil {
			return errPark
		}
		c.event("dlq")
		if !c.activeAllowed(active) {
			return errIntake
		}
	}
	// Retry only the exact same next offset, never rerun a successful handler
	// in this generation just because the commit response was uncertain.
	for attempt := 1; attempt <= c.cfg.Retry.MaxAttempts; attempt++ {
		select {
		case <-active.Done():
			return errIntake
		case c.commitGate <- struct{}{}:
		}
		// The check under mu is the commit admission boundary. A forced
		// stop closes admission synchronously; an admitted call may still
		// finish and must retain its actual broker result.
		if !c.activeAllowed(active) {
			<-c.commitGate
			return errIntake
		}
		started := time.Now()
		err := commit()
		c.observe("commit", time.Since(started))
		<-c.commitGate
		if err == nil {
			c.event("committed")
			c.mu.Lock()
			c.status.LastSuccess = time.Now()
			c.mu.Unlock()
			return nil
		}
		c.event("commit_error")
		if !c.activeAllowed(active) {
			return errIntake
		}
		if errors.Is(err, kafkago.IllegalGeneration) || errors.Is(err, kafkago.UnknownMemberId) || errors.Is(err, kafkago.RebalanceInProgress) {
			return errPark
		}
		if permanentKafka(err) || attempt == c.cfg.Retry.MaxAttempts {
			return errPark
		}
		if !waitContext(active, c.backoff(attempt)) {
			return errIntake
		}
	}
	return errPark
}

func (c *Consumer) backoff(attempt int) time.Duration {
	delay := c.cfg.Retry.InitialBackoff
	for i := 1; i < attempt && delay < c.cfg.Retry.MaxBackoff; i++ {
		delay = min(2*delay, c.cfg.Retry.MaxBackoff)
	}
	return delay/2 + time.Duration(rand.Int64N(int64(delay-delay/2)+1))
}

func messageWithinLimit(msg kafkago.Message, maxBytes int) bool {
	size := len(msg.Key) + len(msg.Value)
	if size > maxBytes || len(msg.Headers) > 128 {
		return false
	}
	for _, h := range msg.Headers {
		size += len(h.Key) + len(h.Value)
		if size > maxBytes {
			return false
		}
	}
	return true
}
