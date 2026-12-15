package kafka

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

func copyMessage(msg kafkago.Message) Message {
	out := Message{
		Topic: msg.Topic, Partition: msg.Partition, Offset: msg.Offset,
		Key: bytes.Clone(msg.Key), Value: bytes.Clone(msg.Value), Time: msg.Time,
		Headers: make([]Header, len(msg.Headers)),
	}
	for i, h := range msg.Headers {
		out.Headers[i] = Header{Key: h.Key, Value: bytes.Clone(h.Value)}
	}
	return out
}

func traceCarrier(msg kafkago.Message) propagation.MapCarrier {
	carrier := propagation.MapCarrier{}
	for _, h := range msg.Headers {
		if h.Key == "traceparent" || h.Key == "tracestate" {
			if len(h.Value) <= 512 {
				carrier[h.Key] = string(h.Value)
			}
		}
	}
	return carrier
}

func (c *Consumer) handle(active context.Context, msg kafkago.Message, handler Handler) (err error) {
	ctx, cancel := context.WithTimeout(active, c.cfg.HandlerTimeout)
	defer cancel()
	ctx = propagation.TraceContext{}.Extract(ctx, traceCarrier(msg))
	ctx, span := otel.Tracer("platform.kafka").Start(ctx, "kafka.consume", trace.WithSpanKind(trace.SpanKindConsumer))
	defer span.End()
	defer func() {
		if recover() != nil {
			err = errors.New("Kafka handler panic")
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			span.SetStatus(codes.Error, "handler failed")
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	return handler(ctx, copyMessage(msg))
}

func (c *Consumer) writeDeadLetter(active context.Context, msg kafkago.Message, attempts int) error {
	// Reserve metadata keys; ambiguous preexisting metadata is never silently
	// overwritten. Original payload and ordinary headers remain byte-exact.
	headers := make([]kafkago.Header, 0, len(msg.Headers)+10)
	for _, h := range msg.Headers {
		if strings.HasPrefix(strings.ToLower(h.Key), "pc-dlq-") {
			c.event("dlq_error")
			return errors.New("Kafka dead letter metadata collision")
		}
		headers = append(headers, kafkago.Header{Key: h.Key, Value: bytes.Clone(h.Value)})
	}
	id := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%d/%d", c.cfg.Group, msg.Topic, msg.Partition, msg.Offset)))
	for _, h := range []kafkago.Header{
		{Key: "pc-dlq-source-id", Value: []byte(fmt.Sprintf("%x", id))},
		{Key: "pc-dlq-source-topic", Value: []byte(msg.Topic)},
		{Key: "pc-dlq-source-partition", Value: []byte(fmt.Sprint(msg.Partition))},
		{Key: "pc-dlq-source-offset", Value: []byte(fmt.Sprint(msg.Offset))},
		{Key: "pc-dlq-source-group", Value: []byte(c.cfg.Group)},
		{Key: "pc-dlq-attempts", Value: []byte(fmt.Sprint(attempts))},
		{Key: "pc-dlq-reason", Value: []byte("handler_failed")},
	} {
		headers = append(headers, h)
	}
	ctx, cancel := context.WithTimeout(active, c.cfg.NetworkTimeout)
	defer cancel()
	ctx = propagation.TraceContext{}.Extract(ctx, traceCarrier(msg))
	ctx, span := otel.Tracer("platform.kafka").Start(ctx, "kafka.dead_letter", trace.WithSpanKind(trace.SpanKindProducer))
	defer span.End()
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	for _, key := range []string{"traceparent", "tracestate"} {
		if value := carrier.Get(key); value != "" {
			headers = append(headers, kafkago.Header{Key: "pc-dlq-" + key, Value: []byte(value)})
		}
	}
	err := c.writer.WriteMessages(ctx, kafkago.Message{
		Key: bytes.Clone(msg.Key), Value: bytes.Clone(msg.Value), Headers: headers,
	})
	if err != nil || ctx.Err() != nil {
		c.event("dlq_error")
		span.SetStatus(codes.Error, "dead letter write failed")
		return errors.New("Kafka dead letter write unconfirmed")
	}
	return nil
}
