package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func (c *Config) ApplyEnvironment() error {
	applyString("APP_HOST", &c.Host)
	if !c.NamedResources() {
		applyString("APP_MYSQL_ADDR", &c.MySQL.Addr)
		applyString("APP_MYSQL_DATABASE", &c.MySQL.Database)
		applyString("APP_MYSQL_USER", &c.MySQL.User)
		applyString("APP_MYSQL_PASSWORD", &c.MySQL.Password)
		applyString("APP_REDIS_ADDR", &c.Redis.Addr)
		applyString("APP_REDIS_USERNAME", &c.Redis.Username)
		applyString("APP_REDIS_PASSWORD", &c.Redis.Password)
	}
	applyString("APP_AUTH_ACCESS_TOKEN_SECRET", &c.Authentication.AccessTokenSecret)
	applyString("APP_ADMIN_BOOTSTRAP_TOKEN", &c.Admin.BootstrapToken)
	applyString("APP_INSTANCE_ID", &c.Authorization.Cluster.InstanceID)

	// Optional structured file logs and OTLP exporter. Keep default deployments independent.
	if mode := strings.TrimSpace(os.Getenv("APP_LOG_MODE")); mode != "" {
		if mode != "console" && mode != "file" {
			return fmt.Errorf("APP_LOG_MODE must be console or file")
		}
		c.Log.Mode = mode
		c.Log.Encoding = "json"
		if mode == "file" {
			path := strings.TrimSpace(os.Getenv("APP_LOG_PATH"))
			if path == "" {
				return fmt.Errorf("APP_LOG_PATH required when APP_LOG_MODE=file")
			}
			c.Log.Path = path
		}
	}
	if endpoint := strings.TrimSpace(os.Getenv("APP_TELEMETRY_ENDPOINT")); endpoint != "" {
		c.Telemetry.Name = "app-api"
		c.Telemetry.Endpoint = endpoint
		c.Telemetry.Batcher = "otlpgrpc"
		c.Telemetry.Sampler = 1.0
	}

	if raw := strings.TrimSpace(os.Getenv("APP_PORT")); raw != "" {
		port, err := strconv.Atoi(raw)
		if err != nil {
			return fmt.Errorf("parse APP_PORT: %w", err)
		}
		c.Port = port
	}
	return nil
}

func applyString(name string, target *string) {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		*target = value
	}
}
