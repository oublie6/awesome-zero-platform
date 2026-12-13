package database

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"
)

func externalConfig(env string) ExternalSQLConfig {
	return ExternalSQLConfig{
		DataSourceEnv: env, MaxOpenConns: 4, MaxIdleConns: 2,
		ConnMaxLifetime: time.Minute, ConnMaxIdleTime: time.Minute, StartupTimeout: time.Second,
	}
}

func TestExternalSQLValidation(t *testing.T) {
	cfg := externalConfig("PC_EXTERNAL_SQL_TEST_DSN")
	t.Setenv(cfg.DataSourceEnv, "")
	if err := cfg.Validate(); err == nil {
		t.Fatal("missing DSN accepted")
	}
	t.Setenv(cfg.DataSourceEnv, "private-dsn")
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	cfg.MaxIdleConns = 5
	if err := cfg.Validate(); err == nil {
		t.Fatal("invalid pool accepted")
	}
}

func TestUnregisteredDMDriverFailsClearly(t *testing.T) {
	if slices.Contains(sql.Drivers(), "dm") {
		t.Skip("approved DM driver registered in this build")
	}
	cfg := externalConfig("PC_DM_TEST_DSN")
	t.Setenv(cfg.DataSourceEnv, "dm://test:private@127.0.0.1:5236")
	cfg.Optional = true
	if db, err := OpenDM(context.Background(), DMConfig(cfg)); db != nil || err == nil {
		t.Fatal("unregistered driver accepted")
	}
}
