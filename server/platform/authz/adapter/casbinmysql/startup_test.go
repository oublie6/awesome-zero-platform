package casbinmysql

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/redis/go-redis/v9"
)

func TestStartupVersionAdvanceDuringReload(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	policy := func(allow bool) *sqlmock.Rows {
		rows := sqlmock.NewRows([]string{"ptype", "v0", "v1", "v2", "v3", "v4", "v5"})
		if allow {
			rows.AddRow("p", "user", "/private", "GET", "", "", "")
		}
		return rows
	}
	version := func(v uint64) {
		mock.ExpectQuery("SELECT version FROM authorization_policy_state").WithArgs(globalPolicyKey).
			WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(v))
	}
	mock.ExpectBegin()
	version(0)
	mock.ExpectQuery("SELECT ptype").WillReturnRows(policy(true))
	mock.ExpectCommit()
	version(0)
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1, DialTimeout: 10 * time.Millisecond})
	defer client.Close()
	e, err := NewClustered(db, client, ClusterConfig{Enabled: true, PollInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	// Force a version advance during the first reload, not just between
	// construction and Start. The second bracket observes stable v2.
	mock.ExpectBegin()
	version(1)
	mock.ExpectQuery("SELECT ptype").WillReturnRows(policy(true))
	mock.ExpectCommit()
	version(2)
	mock.ExpectBegin()
	version(2)
	mock.ExpectQuery("SELECT ptype").WillReturnRows(policy(false))
	mock.ExpectCommit()
	version(2)
	ctx, cancel := context.WithCancel(context.Background())
	if err := e.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	cancel()
	e.Close()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	version(2)
	if err := e.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	if allow, err := e.Enforce(context.Background(), "user", "/private", "GET"); err != nil || allow {
		t.Fatal("revoked policy remains")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestStartupReloadFailureDoesNotAdvanceVersion(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT version").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(0))
	mock.ExpectQuery("SELECT ptype").WillReturnRows(sqlmock.NewRows([]string{"ptype", "v0", "v1", "v2", "v3", "v4", "v5"}))
	mock.ExpectCommit()
	mock.ExpectQuery("SELECT version").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(0))
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})
	defer client.Close()
	e, err := NewClustered(db, client, ClusterConfig{Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT version").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(2))
	failure := errors.New("load failed")
	mock.ExpectQuery("SELECT ptype").WillReturnError(failure)
	mock.ExpectRollback()
	if err := e.Start(context.Background()); !errors.Is(err, failure) {
		t.Fatalf("startup error=%v", err)
	}
	local, _, syncErr, _, _ := e.syncSnapshot()
	if local != 0 || syncErr == nil {
		t.Fatal("failed load incorrectly marked synchronized")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestUnconfirmedPolicyNeverGrants(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows := func() *sqlmock.Rows {
		return sqlmock.NewRows([]string{"ptype", "v0", "v1", "v2", "v3", "v4", "v5"})
	}
	version := func(v int) {
		mock.ExpectQuery("SELECT version FROM authorization_policy_state").WithArgs(globalPolicyKey).
			WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(v))
	}
	mock.ExpectBegin()
	version(0)
	mock.ExpectQuery("SELECT ptype").WillReturnRows(rows())
	mock.ExpectCommit()
	version(0)
	e, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	for v := 1; v <= 5; v += 2 {
		mock.ExpectBegin()
		version(v)
		mock.ExpectQuery("SELECT ptype").WillReturnRows(rows().AddRow("p", "user", "/private", "GET", "", "", ""))
		mock.ExpectCommit()
		version(v + 1)
	}
	if err := e.reloadStablePolicy(context.Background(), 0); err == nil {
		t.Fatal("unstable policy accepted")
	}
	if allowed, err := e.Enforce(context.Background(), "user", "/private", "GET"); err == nil || allowed {
		t.Fatal("unconfirmed candidate granted access")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
