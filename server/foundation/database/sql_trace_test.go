package database

import (
	"context"
	"errors"
	"strings"
	"testing"

	mysql "github.com/go-sql-driver/mysql"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestSQLDriverErrorTraceRedaction(t *testing.T) {
	const private = "private-email@example.invalid"
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer provider.Shutdown(context.Background())
	ctx, parent := provider.Tracer("test").Start(context.Background(), "request")
	defer parent.End()
	db, mock := newMockDB(t)
	conn := WrapSqlConn(db)
	failure := &mysql.MySQLError{Number: 1062, Message: "Duplicate entry '" + private + "'"}
	mock.ExpectExec("UPDATE identity_accounts").WillReturnError(failure)
	_, err := conn.ExecCtx(ctx, "UPDATE identity_accounts SET email_key=?", private)
	if !errors.Is(err, failure) {
		t.Fatal("original error identity lost")
	}
	mock.ExpectQuery("SELECT email_key").WillReturnError(failure)
	var value string
	if err := conn.QueryRowCtx(ctx, &value, "SELECT email_key FROM identity_accounts"); !errors.Is(err, failure) {
		t.Fatal("query lost original error")
	}
	mock.ExpectPrepare("UPDATE identity_accounts").ExpectExec().WillReturnError(failure)
	stmt, err := conn.PrepareCtx(ctx, "UPDATE identity_accounts SET email_key=?")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stmt.ExecCtx(ctx, private); !errors.Is(err, failure) {
		t.Fatal("prepared statement lost original error")
	}
	if err := stmt.Close(); err != nil {
		t.Fatal(err)
	}
	spans := recorder.Ended()
	if len(spans) < 4 {
		t.Fatal("missing SQL operation spans")
	}
	failed := 0
	for _, span := range spans {
		if span.Parent().SpanID() != parent.SpanContext().SpanID() {
			t.Fatal("lost request parent")
		}
		if span.Status().Code == codes.Error {
			failed++
		}
		if strings.Contains(span.Status().Description, private) {
			t.Fatal("private SQL status")
		}
		for _, event := range span.Events() {
			for _, attr := range event.Attributes {
				if strings.Contains(attr.Value.AsString(), private) {
					t.Fatal("private SQL exception")
				}
			}
		}
		for _, attr := range span.Attributes() {
			if strings.Contains(attr.Value.AsString(), private) {
				t.Fatal("private SQL attribute")
			}
		}
	}
	if failed != 3 {
		t.Fatalf("failed operation spans=%d", failed)
	}
	assertMock(t, db, mock)
}
