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
	mock.ExpectQuery("SELECT ptype").WillReturnRows(policy(true))
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1, DialTimeout: 10 * time.Millisecond})
	defer client.Close()
	e, err := NewClustered(db, client, ClusterConfig{Enabled: true, PollInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	// Force a version advance during the first reload, not just between
	// construction and Start. The second bracket observes stable v2.
	version(1)
	mock.ExpectQuery("SELECT ptype").WillReturnRows(policy(true))
	version(2)
	version(2)
	mock.ExpectQuery("SELECT ptype").WillReturnRows(policy(false))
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
	mock.ExpectQuery("SELECT ptype").WillReturnRows(sqlmock.NewRows([]string{"ptype", "v0", "v1", "v2", "v3", "v4", "v5"}))
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})
	defer client.Close()
	e, err := NewClustered(db, client, ClusterConfig{Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery("SELECT version").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(2))
	failure := errors.New("load failed")
	mock.ExpectQuery("SELECT ptype").WillReturnError(failure)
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
