package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// ExternalSQLConfig owns pool settings only; the DSN and SQL dialect are
// specific to the database type. The DSN is never logged.
type ExternalSQLConfig struct {
	DataSourceEnv   string
	MaxOpenConns    int           `json:",default=16"`
	MaxIdleConns    int           `json:",default=4"`
	ConnMaxLifetime time.Duration `json:",default=30m"`
	ConnMaxIdleTime time.Duration `json:",default=5m"`
	StartupTimeout  time.Duration `json:",default=5s"`
	Optional        bool          `json:",optional"`
}

type DMConfig ExternalSQLConfig
type PostgreSQLConfig ExternalSQLConfig

var envName = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*$")

func (c ExternalSQLConfig) Validate() error {
	if !envName.MatchString(c.DataSourceEnv) {
		return fmt.Errorf("database DSN environment reference is invalid")
	}
	if value, ok := os.LookupEnv(c.DataSourceEnv); !ok || strings.TrimSpace(value) == "" {
		return fmt.Errorf("database DSN environment variable is missing")
	}
	if c.MaxOpenConns < 1 || c.MaxIdleConns < 0 || c.MaxIdleConns > c.MaxOpenConns ||
		c.ConnMaxLifetime <= 0 || c.ConnMaxIdleTime <= 0 || c.StartupTimeout <= 0 {
		return fmt.Errorf("database pool or timeout configuration is invalid")
	}
	return nil
}

// OpenPostgreSQL uses the pgx database/sql adapter. The platform's internal
// MySQL schema and repository SQL are never translated or migrated.
func OpenPostgreSQL(ctx context.Context, cfg PostgreSQLConfig) (*Resource, error) {
	return openExternal(ctx, "postgresql", "pgx", ExternalSQLConfig(cfg))
}

// OpenDM expects an approved official DM driver registered as "dm" by the
// consuming build. Default builds do not redistribute the vendor's driver.
func OpenDM(ctx context.Context, cfg DMConfig) (*Resource, error) {
	return openExternal(ctx, "dm", "dm", ExternalSQLConfig(cfg))
}

func openExternal(ctx context.Context, kind, driver string, cfg ExternalSQLConfig) (*Resource, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	db, err := sql.Open(driver, os.Getenv(cfg.DataSourceEnv))
	if err != nil {
		return nil, fmt.Errorf("%s driver unavailable or configuration invalid", kind)
	}
	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(cfg.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	db.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)
	r := &Resource{
		db:        db,
		sqlConn:   sqlx.NewSqlConnFromDB(db),
		closeFn:   db.Close,
		pingFn:    db.PingContext,
		beginTxFn: db.BeginTx,
	}
	if cfg.Optional {
		return r, nil
	}
	checkCtx, cancel := context.WithTimeout(ctx, cfg.StartupTimeout)
	defer cancel()
	if err := r.Ping(checkCtx); err != nil {
		_ = r.Close()
		return nil, &StartupError{Dependency: kind, Cause: err}
	}
	return r, nil
}
