package database

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"
)

func TestExternalPostgreSQLReal(t *testing.T) {
	if os.Getenv("PC_EXTERNAL_TESTS") != "1" {
		t.Skip("external integration disabled")
	}
	cfg := externalConfig("PC_PG_DSN")
	cfg.StartupTimeout = 5 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	a, err := OpenPostgreSQL(ctx, PostgreSQLConfig(cfg))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := OpenPostgreSQL(ctx, PostgreSQLConfig(cfg))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if a.DB() == b.DB() || a.DB().Stats().MaxOpenConnections != cfg.MaxOpenConns {
		t.Fatal("pool configuration or isolation violated")
	}
	var row struct {
		Value int `db:"value"`
	}
	if err := a.SqlConn().QueryRowCtx(ctx, &row, "SELECT $1::int AS value", 42); err != nil || row.Value != 42 {
		t.Fatalf("PostgreSQL query failed: value=%d error=%v", row.Value, err)
	}
	if err := a.WithinTransaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var n int
		return tx.QueryRowContext(ctx, "SELECT 1").Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
}
