package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"math"
	"time"
)

type connectionContextKey struct{}
type advisoryLockContextKey struct{}

type connectionScope struct {
	db   *sql.DB
	conn *sql.Conn
}

type heldLock struct {
	conn   *sql.Conn
	name   string
	parent *heldLock
}

// BoundConnection returns the reserved connection only for its owning pool.
// A scope is synchronous: do not retain its context or use it in background
// work. A closed scoped connection must fail, never fall back to the pool.
func BoundConnection(ctx context.Context, db *sql.DB) *sql.Conn {
	scope, _ := ctx.Value(connectionContextKey{}).(*connectionScope)
	if scope != nil && scope.db == db {
		return scope.conn
	}
	return nil
}

// WithConnection reserves one connection for all SQL in a synchronous scope.
// Nested calls for the same pool reuse it.
func WithConnection(ctx context.Context, db *sql.DB, fn func(context.Context) error) error {
	return withConnection(ctx, ctx, db, fn)
}

func withConnection(ctx, acquireCtx context.Context, db *sql.DB, fn func(context.Context) error) error {
	if db == nil || fn == nil {
		return fmt.Errorf("mysql database and callback are required")
	}
	if err := acquireCtx.Err(); err != nil {
		return err
	}
	if BoundConnection(ctx, db) != nil {
		return fn(ctx)
	}
	if scope, _ := ctx.Value(connectionContextKey{}).(*connectionScope); scope != nil {
		return fmt.Errorf("cannot nest connection scopes for different pools")
	}
	conn, err := db.Conn(acquireCtx)
	if err != nil {
		return fmt.Errorf("reserve mysql connection: %w", err)
	}
	defer conn.Close()
	return fn(context.WithValue(ctx, connectionContextKey{}, &connectionScope{db: db, conn: conn}))
}

// BeginTx preserves the caller's transaction boundary on the scoped
// connection, if present, or on the ordinary owned pool otherwise.
func BeginTx(ctx context.Context, db *sql.DB, opts *sql.TxOptions) (*sql.Tx, error) {
	if conn := BoundConnection(ctx, db); conn != nil {
		return conn.BeginTx(ctx, opts)
	}
	return db.BeginTx(ctx, opts)
}

// WithAdvisoryLock executes fn on the connection that holds the MySQL named
// lock. The callback must use the scoped context for all its SQL. Waiters
// cannot starve the holder of a second connection; one connection is enough.
// Reentry is tied to the actual connection and lock name, not a global name.
func WithAdvisoryLock(ctx context.Context, db *sql.DB, name string, timeout time.Duration, fn func(context.Context) error) error {
	if db == nil || name == "" || fn == nil || timeout <= 0 {
		return fmt.Errorf("mysql database, lock name, positive timeout and callback are required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if conn := BoundConnection(ctx, db); conn != nil {
		for held, _ := ctx.Value(advisoryLockContextKey{}).(*heldLock); held != nil; held = held.parent {
			if held.conn == conn && held.name == name {
				return fn(ctx)
			}
		}
	}
	acquireCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return withConnection(ctx, acquireCtx, db, func(lockCtx context.Context) (err error) {
		conn := BoundConnection(lockCtx, db)
		seconds := int64(math.Ceil(timeout.Seconds()))
		var acquired sql.NullInt64
		if err := conn.QueryRowContext(acquireCtx, "SELECT GET_LOCK(?, ?)", name, seconds).Scan(&acquired); err != nil {
			// An ambiguous acquisition must not return a possibly locked
			// physical session to the pool.
			discardConnection(conn)
			return fmt.Errorf("acquire mysql advisory lock %q: %w", name, err)
		}
		cancel()
		if !acquired.Valid || acquired.Int64 != 1 {
			return fmt.Errorf("acquire mysql advisory lock %q: timed out", name)
		}
		defer func() {
			releaseCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			var released sql.NullInt64
			releaseErr := conn.QueryRowContext(releaseCtx, "SELECT RELEASE_LOCK(?)", name).Scan(&released)
			if releaseErr != nil || !released.Valid || released.Int64 != 1 {
				discardConnection(conn)
				err = errors.Join(err, fmt.Errorf("release mysql advisory lock %q: ownership not confirmed", name))
			}
		}()
		parent, _ := lockCtx.Value(advisoryLockContextKey{}).(*heldLock)
		return fn(context.WithValue(lockCtx, advisoryLockContextKey{}, &heldLock{conn: conn, name: name, parent: parent}))
	})
}

func discardConnection(conn *sql.Conn) {
	// database/sql discards a physical session when Raw returns ErrBadConn.
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}
