package resources

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/oublie6/awesome-zero-platform/server/foundation/cache"
	"github.com/oublie6/awesome-zero-platform/server/foundation/database"
	"github.com/oublie6/awesome-zero-platform/server/foundation/httpclient"
	"github.com/oublie6/awesome-zero-platform/server/foundation/kafka"
	"github.com/oublie6/awesome-zero-platform/server/foundation/nacos"
)

const DefaultName = "platform"

type Config struct {
	MySQL          map[string]database.Config           `json:",optional"`
	DM             map[string]database.DMConfig         `json:",optional"`
	PostgreSQL     map[string]database.PostgreSQLConfig `json:",optional"`
	Redis          map[string]cache.Config              `json:",optional"`
	Kafka          map[string]kafka.Config              `json:",optional"`
	KafkaConsumers map[string]kafka.ConsumerConfig      `json:",optional"`
	Nacos          map[string]nacos.Config              `json:",optional"`
	HTTP           map[string]httpclient.Config         `json:",optional"`
}

type Bindings struct {
	Database     string             `json:",optional"`
	SessionRedis string             `json:",optional"`
	CacheRedis   string             `json:",optional"`
	Registration nacos.Registration `json:",optional"`
}

func (c Config) Configured() bool {
	return len(c.MySQL)+len(c.Redis)+len(c.DM)+len(c.PostgreSQL)+len(c.Kafka)+len(c.KafkaConsumers)+len(c.Nacos)+len(c.HTTP) != 0
}

var validName = regexp.MustCompile("^[a-z][a-z0-9_-]{0,63}$")
var validEnv = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*$")

func sortedKeys[T any](items map[string]T) []string {
	keys := make([]string, 0, len(items))
	for key := range items {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func password(value, env string) (string, error) {
	if env == "" {
		return value, nil
	}
	if value != "" || !validEnv.MatchString(env) {
		return "", fmt.Errorf("invalid or conflicting password source")
	}
	resolved, ok := os.LookupEnv(env)
	if !ok || strings.TrimSpace(resolved) == "" {
		return "", fmt.Errorf("password environment variable is missing")
	}
	return resolved, nil
}

// Prepare returns an independent validated configuration before any connection
// is opened. Do not log the returned configuration: it contains credentials.
func (c Config) Prepare(b Bindings) (Config, error) {
	out := Config{
		MySQL:          make(map[string]database.Config, len(c.MySQL)),
		DM:             make(map[string]database.DMConfig, len(c.DM)),
		PostgreSQL:     make(map[string]database.PostgreSQLConfig, len(c.PostgreSQL)),
		Redis:          make(map[string]cache.Config, len(c.Redis)),
		Kafka:          make(map[string]kafka.Config, len(c.Kafka)),
		KafkaConsumers: make(map[string]kafka.ConsumerConfig, len(c.KafkaConsumers)),
		Nacos:          make(map[string]nacos.Config, len(c.Nacos)),
		HTTP:           make(map[string]httpclient.Config, len(c.HTTP)),
	}
	for _, name := range sortedKeys(c.MySQL) {
		if !validName.MatchString(name) {
			return Config{}, fmt.Errorf("invalid MySQL resource name")
		}
		cfg := c.MySQL[name]
		var err error
		cfg.Password, err = password(cfg.Password, cfg.PasswordEnv)
		if err != nil {
			return Config{}, fmt.Errorf("mysql/%s: %w", name, err)
		}
		cfg.PasswordEnv = ""
		cfg.Prepare()
		if err := cfg.Validate(); err != nil {
			return Config{}, fmt.Errorf("mysql/%s: %w", name, err)
		}
		out.MySQL[name] = cfg
	}
	for _, name := range sortedKeys(c.DM) {
		if !validName.MatchString(name) {
			return Config{}, fmt.Errorf("invalid DM resource name")
		}
		cfg := c.DM[name]
		if err := database.ExternalSQLConfig(cfg).Validate(); err != nil {
			return Config{}, fmt.Errorf("dm/%s: %w", name, err)
		}
		out.DM[name] = cfg
	}
	for _, name := range sortedKeys(c.PostgreSQL) {
		if !validName.MatchString(name) {
			return Config{}, fmt.Errorf("invalid PostgreSQL resource name")
		}
		cfg := c.PostgreSQL[name]
		if err := database.ExternalSQLConfig(cfg).Validate(); err != nil {
			return Config{}, fmt.Errorf("postgresql/%s: %w", name, err)
		}
		out.PostgreSQL[name] = cfg
	}
	for _, name := range sortedKeys(c.Redis) {
		if !validName.MatchString(name) {
			return Config{}, fmt.Errorf("invalid Redis resource name")
		}
		cfg := c.Redis[name]
		var err error
		cfg.Password, err = password(cfg.Password, cfg.PasswordEnv)
		if err != nil {
			return Config{}, fmt.Errorf("redis/%s: %w", name, err)
		}
		cfg.PasswordEnv = ""
		cfg.Prepare()
		if err := cfg.Validate(); err != nil {
			return Config{}, fmt.Errorf("redis/%s: %w", name, err)
		}
		out.Redis[name] = cfg
	}
	for _, name := range sortedKeys(c.Kafka) {
		if !validName.MatchString(name) {
			return Config{}, fmt.Errorf("invalid Kafka resource name")
		}
		cfg := c.Kafka[name]
		if err := cfg.Validate(); err != nil {
			return Config{}, fmt.Errorf("kafka/%s: %w", name, err)
		}
		cfg.Brokers = append([]string(nil), cfg.Brokers...)
		out.Kafka[name] = cfg
	}
	seenConsumers := make(map[string]bool, len(c.KafkaConsumers))
	for _, name := range sortedKeys(c.KafkaConsumers) {
		if !validName.MatchString(name) {
			return Config{}, fmt.Errorf("invalid Kafka consumer resource name")
		}
		cfg := c.KafkaConsumers[name].Prepare()
		if err := cfg.Validate(); err != nil {
			return Config{}, fmt.Errorf("kafka-consumer/%s: %w", name, err)
		}
		identity := cfg.Identity()
		if seenConsumers[identity] {
			return Config{}, fmt.Errorf("duplicate Kafka consumer subscription")
		}
		seenConsumers[identity] = true
		out.KafkaConsumers[name] = cfg
	}
	for _, name := range sortedKeys(c.Nacos) {
		if !validName.MatchString(name) {
			return Config{}, fmt.Errorf("invalid Nacos resource name")
		}
		cfg := c.Nacos[name]
		if err := cfg.Validate(); err != nil {
			return Config{}, fmt.Errorf("nacos/%s: %w", name, err)
		}
		cfg.Servers = append([]nacos.Server(nil), cfg.Servers...)
		out.Nacos[name] = cfg
	}
	for _, name := range sortedKeys(c.HTTP) {
		if !validName.MatchString(name) {
			return Config{}, fmt.Errorf("invalid HTTP resource name")
		}
		cfg := c.HTTP[name]
		if err := cfg.Validate(); err != nil {
			return Config{}, fmt.Errorf("http/%s: %w", name, err)
		}
		if cfg.Nacos != "" {
			registry, ok := out.Nacos[cfg.Nacos]
			if !ok || (!cfg.Optional && registry.Optional) {
				return Config{}, fmt.Errorf("http/%s: invalid Nacos resource reference", name)
			}
		}
		cfg.AllowedCIDRs = append([]string(nil), cfg.AllowedCIDRs...)
		out.HTTP[name] = cfg
	}
	if err := b.Registration.Validate(); err != nil {
		return Config{}, err
	}
	if b.Registration.Enabled() {
		if _, ok := out.Nacos[b.Registration.Nacos]; !ok {
			return Config{}, fmt.Errorf("registration references missing Nacos resource")
		}
	}
	db, ok := out.MySQL[b.Database]
	if !ok || db.Optional {
		return Config{}, fmt.Errorf("platform database must reference a required MySQL resource")
	}
	session, ok := out.Redis[b.SessionRedis]
	if !ok || session.Optional {
		return Config{}, fmt.Errorf("platform session must reference a required Redis resource")
	}
	model, ok := out.Redis[b.CacheRedis]
	if !ok || model.Optional {
		return Config{}, fmt.Errorf("platform cache must reference a required Redis resource")
	}
	return out, nil
}
