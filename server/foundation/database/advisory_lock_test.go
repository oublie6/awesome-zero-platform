package database

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestWithAdvisoryLockIsReentrantInCallbackContext(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(`SELECT GET_LOCK\(\?, \?\)`).
		WithArgs("shared-lock", int64(2)).
		WillReturnRows(sqlmock.NewRows([]string{"acquired"}).AddRow(1))
	mock.ExpectQuery(`SELECT RELEASE_LOCK\(\?\)`).
		WithArgs("shared-lock").
		WillReturnRows(sqlmock.NewRows([]string{"released"}).AddRow(1))

	calls := 0
	err = WithAdvisoryLock(context.Background(), db, "shared-lock", 1500*time.Millisecond, func(lockCtx context.Context) error {
		calls++
		return WithAdvisoryLock(lockCtx, db, "shared-lock", time.Second, func(context.Context) error {
			calls++
			return nil
		})
	})
	if err != nil {
		t.Fatalf("WithAdvisoryLock() error = %v", err)
	}
	if calls != 2 {
		t.Fatalf("callback calls = %d, want 2", calls)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func TestAdvisoryLockUsesOneConnectionForSQLAndTransactions(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	mock.ExpectQuery("SELECT GET_LOCK").WithArgs("scope", int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"acquired"}).AddRow(1))
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT value").WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow(7))
	mock.ExpectCommit()
	mock.ExpectBegin()
	mock.ExpectExec("UPDATE test").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	mock.ExpectQuery("SELECT RELEASE_LOCK").WithArgs("scope").
		WillReturnRows(sqlmock.NewRows([]string{"released"}).AddRow(1))
	r := &Resource{db: db, beginTxFn: db.BeginTx}
	err = WithAdvisoryLock(ctx, db, "scope", time.Second, func(lockCtx context.Context) error {
		var value int
		if err := WrapSqlConn(db).QueryRowCtx(lockCtx, &value, "SELECT value"); err != nil {
			return err
		}
		if value != 7 {
			t.Fatalf("value=%d", value)
		}
		return r.WithinTransaction(lockCtx, func(txCtx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(txCtx, "UPDATE test")
			return err
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if stats := db.Stats(); stats.InUse != 0 || stats.WaitCount != 0 {
		t.Fatalf("connection scope leaked or waited for itself: %+v", stats)
	}
}

func TestAdvisoryLockReleaseFailureIsNotSuccess(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery("SELECT GET_LOCK").WithArgs("scope", int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"acquired"}).AddRow(1))
	mock.ExpectQuery("SELECT RELEASE_LOCK").WithArgs("scope").
		WillReturnRows(sqlmock.NewRows([]string{"released"}).AddRow(0))
	mock.ExpectClose()
	failure := errors.New("callback failed")
	err = WithAdvisoryLock(context.Background(), db, "scope", time.Second, func(context.Context) error {
		return failure
	})
	if err == nil || !errors.Is(err, failure) || err == failure {
		t.Fatalf("release failure lost: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
