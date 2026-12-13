package resources

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/oublie6/awesome-zero-platform/server/foundation/cache"
	"github.com/oublie6/awesome-zero-platform/server/foundation/database"
)

const DefaultName = "platform"

type Config struct {
	MySQL map[string]database.Config `json:",optional"`
	Redis map[string]cache.Config    `json:",optional"`
}

type Bindings struct {
	Database     string `json:",optional"`
	SessionRedis string `json:",optional"`
	CacheRedis   string `json:",optional"`
}

func (c Config) Configured() bool {
	return len(c.MySQL) != 0 || len(c.Redis) != 0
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
		MySQL: make(map[string]database.Config, len(c.MySQL)),
		Redis: make(map[string]cache.Config, len(c.Redis)),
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
