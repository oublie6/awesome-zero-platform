package kafka

import (
	"context"
	"testing"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestConsumerTraceParentAndCancellation(t *testing.T) {
	c := unitConsumer(t)
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	old := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	defer func() {
		otel.SetTracerProvider(old)
		_ = provider.Shutdown(context.Background())
	}()
	id, err := trace.TraceIDFromHex("11111111111111111111111111111111")
	if err != nil {
		t.Fatal(err)
	}
	parent, err := trace.SpanIDFromHex("2222222222222222")
	if err != nil {
		t.Fatal(err)
	}
	msg := kafkago.Message{Headers: []kafkago.Header{
		{Key: "traceparent", Value: []byte("00-11111111111111111111111111111111-2222222222222222-01")},
		{Key: "baggage", Value: []byte("private=value")},
	}}
	if err := c.handle(context.Background(), msg, func(ctx context.Context, _ Message) error {
		if trace.SpanContextFromContext(ctx).TraceID() != id {
			t.Fatal("trace not propagated to actual handler")
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("handler deadline missing")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	spans := recorder.Ended()
	if len(spans) != 1 || spans[0].Parent().SpanID() != parent || spans[0].SpanContext().TraceID() != id {
		t.Fatal("unexpected actual exported span parent")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.handle(ctx, msg, func(context.Context, Message) error {
		t.Fatal("canceled handler admitted")
		return nil
	}); err == nil {
		t.Fatal("cancellation lost")
	}
}
