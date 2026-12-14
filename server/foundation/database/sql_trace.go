package database

import (
	"context"
	"database/sql"
	"errors"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
	zerotrace "github.com/zeromicro/go-zero/core/trace"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// sqlx v1.10.2 records raw driver errors in span status and exceptions.
// Keep its SQL execution, decoding and breaker semantics, but own the
// operation span at this adapter boundary. Only the inner sqlx spans are
// suppressed; the caller's provider, context and original error are preserved.
type mutedSQLParent struct {
	trace.Span
}

func (mutedSQLParent) TracerProvider() trace.TracerProvider {
	return noop.NewTracerProvider()
}

func beginSQLOperation(ctx context.Context, method string) (context.Context, context.Context, func(error)) {
	active, span := zerotrace.TracerFromContext(ctx).Start(ctx, "sql", trace.WithSpanKind(trace.SpanKindClient))
	span.SetAttributes(attribute.String("sql.method", method))
	inner := trace.ContextWithSpan(active, mutedSQLParent{Span: span})
	return active, inner, func(err error) {
		if err == nil || errors.Is(err, sql.ErrNoRows) {
			span.SetStatus(codes.Ok, "")
		} else {
			span.SetStatus(codes.Error, "SQL operation failed")
			span.RecordError(errors.New("SQL operation failed"))
		}
		span.End()
	}
}

type safeSQLSession struct {
	session sqlx.Session
	db      *sql.DB
}

type safeSQLConn struct {
	safeSQLSession
	conn sqlx.SqlConn
}

type safeSQLStmt struct {
	stmt sqlx.StmtSession
}

func protectSQLConn(db *sql.DB, conn sqlx.SqlConn) sqlx.SqlConn {
	return &safeSQLConn{safeSQLSession: safeSQLSession{session: conn, db: db}, conn: conn}
}

// go-zero accepts sql.Tx sessions, but not sql.Conn sessions. In a reserved
// scope use a short native transaction for each standalone statement and
// retain go-zero decoding. Explicit multi-statement transactions use the
// same connection and their original boundaries.
func (s *safeSQLSession) run(ctx context.Context, fn func(sqlx.Session) error) error {
	if conn := BoundConnection(ctx, s.db); conn != nil {
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := fn(sqlx.NewSessionFromTx(tx)); err != nil {
			return err
		}
		return tx.Commit()
	}
	return fn(s.session)
}

func (c *safeSQLConn) RawDB() (*sql.DB, error) {
	return c.conn.RawDB()
}

func (c *safeSQLConn) Transact(fn func(sqlx.Session) error) error {
	return c.TransactCtx(context.Background(), func(_ context.Context, session sqlx.Session) error {
		return fn(session)
	})
}

func (c *safeSQLConn) TransactCtx(ctx context.Context, fn func(context.Context, sqlx.Session) error) (err error) {
	active, inner, finish := beginSQLOperation(ctx, "Transact")
	defer func() { finish(err) }()
	if conn := BoundConnection(ctx, c.db); conn != nil {
		tx, err := conn.BeginTx(inner, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := fn(active, &safeSQLSession{session: sqlx.NewSessionFromTx(tx)}); err != nil {
			return err
		}
		return tx.Commit()
	}
	return c.conn.TransactCtx(inner, func(_ context.Context, session sqlx.Session) error {
		return fn(active, &safeSQLSession{session: session})
	})
}

func (s *safeSQLSession) Prepare(query string) (sqlx.StmtSession, error) {
	return s.PrepareCtx(context.Background(), query)
}

func (s *safeSQLSession) PrepareCtx(ctx context.Context, query string) (stmt sqlx.StmtSession, err error) {
	_, inner, finish := beginSQLOperation(ctx, "Prepare")
	defer func() { finish(err) }()
	if BoundConnection(ctx, s.db) != nil {
		return nil, errors.New("prepared statements cannot escape a reserved connection scope")
	}
	stmt, err = s.session.PrepareCtx(inner, query)
	if err != nil {
		return nil, err
	}
	return &safeSQLStmt{stmt: stmt}, nil
}

func (s *safeSQLStmt) Close() error {
	return s.stmt.Close()
}

func (s *safeSQLSession) Exec(query string, args ...any) (sql.Result, error) {
	return s.ExecCtx(context.Background(), query, args...)
}

func (s *safeSQLSession) ExecCtx(ctx context.Context, query string, args ...any) (result sql.Result, err error) {
	_, inner, finish := beginSQLOperation(ctx, "Exec")
	defer func() { finish(err) }()
	err = s.run(inner, func(session sqlx.Session) error {
		var err error
		result, err = session.ExecCtx(inner, query, args...)
		return err
	})
	return result, err
}

func (s *safeSQLSession) QueryRow(v any, query string, args ...any) error {
	return s.QueryRowCtx(context.Background(), v, query, args...)
}

func (s *safeSQLSession) QueryRowCtx(ctx context.Context, v any, query string, args ...any) (err error) {
	_, inner, finish := beginSQLOperation(ctx, "QueryRow")
	defer func() { finish(err) }()
	return s.run(inner, func(session sqlx.Session) error {
		return session.QueryRowCtx(inner, v, query, args...)
	})
}

func (s *safeSQLSession) QueryRowPartial(v any, query string, args ...any) error {
	return s.QueryRowPartialCtx(context.Background(), v, query, args...)
}

func (s *safeSQLSession) QueryRowPartialCtx(ctx context.Context, v any, query string, args ...any) (err error) {
	_, inner, finish := beginSQLOperation(ctx, "QueryRowPartial")
	defer func() { finish(err) }()
	return s.run(inner, func(session sqlx.Session) error {
		return session.QueryRowPartialCtx(inner, v, query, args...)
	})
}

func (s *safeSQLSession) QueryRows(v any, query string, args ...any) error {
	return s.QueryRowsCtx(context.Background(), v, query, args...)
}

func (s *safeSQLSession) QueryRowsCtx(ctx context.Context, v any, query string, args ...any) (err error) {
	_, inner, finish := beginSQLOperation(ctx, "QueryRows")
	defer func() { finish(err) }()
	return s.run(inner, func(session sqlx.Session) error {
		return session.QueryRowsCtx(inner, v, query, args...)
	})
}

func (s *safeSQLSession) QueryRowsPartial(v any, query string, args ...any) error {
	return s.QueryRowsPartialCtx(context.Background(), v, query, args...)
}

func (s *safeSQLSession) QueryRowsPartialCtx(ctx context.Context, v any, query string, args ...any) (err error) {
	_, inner, finish := beginSQLOperation(ctx, "QueryRowsPartial")
	defer func() { finish(err) }()
	return s.run(inner, func(session sqlx.Session) error {
		return session.QueryRowsPartialCtx(inner, v, query, args...)
	})
}

func (s *safeSQLStmt) Exec(args ...any) (sql.Result, error) {
	return s.ExecCtx(context.Background(), args...)
}

func (s *safeSQLStmt) ExecCtx(ctx context.Context, args ...any) (result sql.Result, err error) {
	_, inner, finish := beginSQLOperation(ctx, "Exec")
	defer func() { finish(err) }()
	return s.stmt.ExecCtx(inner, args...)
}

func (s *safeSQLStmt) QueryRow(v any, args ...any) error {
	return s.QueryRowCtx(context.Background(), v, args...)
}

func (s *safeSQLStmt) QueryRowCtx(ctx context.Context, v any, args ...any) (err error) {
	_, inner, finish := beginSQLOperation(ctx, "QueryRow")
	defer func() { finish(err) }()
	return s.stmt.QueryRowCtx(inner, v, args...)
}

func (s *safeSQLStmt) QueryRowPartial(v any, args ...any) error {
	return s.QueryRowPartialCtx(context.Background(), v, args...)
}

func (s *safeSQLStmt) QueryRowPartialCtx(ctx context.Context, v any, args ...any) (err error) {
	_, inner, finish := beginSQLOperation(ctx, "QueryRowPartial")
	defer func() { finish(err) }()
	return s.stmt.QueryRowPartialCtx(inner, v, args...)
}

func (s *safeSQLStmt) QueryRows(v any, args ...any) error {
	return s.QueryRowsCtx(context.Background(), v, args...)
}

func (s *safeSQLStmt) QueryRowsCtx(ctx context.Context, v any, args ...any) (err error) {
	_, inner, finish := beginSQLOperation(ctx, "QueryRows")
	defer func() { finish(err) }()
	return s.stmt.QueryRowsCtx(inner, v, args...)
}

func (s *safeSQLStmt) QueryRowsPartial(v any, args ...any) error {
	return s.QueryRowsPartialCtx(context.Background(), v, args...)
}

func (s *safeSQLStmt) QueryRowsPartialCtx(ctx context.Context, v any, args ...any) (err error) {
	_, inner, finish := beginSQLOperation(ctx, "QueryRowsPartial")
	defer func() { finish(err) }()
	return s.stmt.QueryRowsPartialCtx(inner, v, args...)
}

// ScanBoundRow scans a single native row on the reserved connection. It is
// intentionally narrow; normal SQL decoding continues to use go-zero.
func ScanBoundRow(ctx context.Context, conn *sql.Conn, query string, args []any, dest ...any) (err error) {
	_, inner, finish := beginSQLOperation(ctx, "QueryRow")
	defer func() { finish(err) }()
	return conn.QueryRowContext(inner, query, args...).Scan(dest...)
}
