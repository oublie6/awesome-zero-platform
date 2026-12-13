package config

import (
	"fmt"

	"github.com/oublie6/awesome-zero-platform/server/foundation/cache"
	"github.com/oublie6/awesome-zero-platform/server/foundation/database"
	"github.com/oublie6/awesome-zero-platform/server/foundation/resources"
)

func (c Config) NamedResources() bool {
	return c.Resources.Configured() || c.Platform.Database != "" || c.Platform.SessionRedis != "" ||
		c.Platform.CacheRedis != "" || c.Platform.Registration.Enabled()
}

// ResolveResources keeps the singleton configuration compatible while named
// mode binds each platform role explicitly. Never merge legacy credentials
// into named instances.
func (c *Config) ResolveResources() (resources.Config, resources.Bindings, error) {
	named := c.NamedResources()
	spec, bindings := c.Resources, c.Platform
	if named {
		if c.MySQL.Database != "" || c.MySQL.User != "" || c.MySQL.Password != "" || c.MySQL.PasswordEnv != "" ||
			c.Redis.Addr != "" || c.Redis.Username != "" || c.Redis.Password != "" || c.Redis.PasswordEnv != "" {
			return resources.Config{}, resources.Bindings{}, fmt.Errorf("legacy MySQL/Redis and named Resources cannot be combined")
		}
	} else {
		spec = resources.Config{
			MySQL: map[string]database.Config{resources.DefaultName: c.MySQL},
			Redis: map[string]cache.Config{resources.DefaultName: c.Redis},
		}
		bindings = resources.Bindings{
			Database: resources.DefaultName, SessionRedis: resources.DefaultName, CacheRedis: resources.DefaultName,
		}
	}
	prepared, err := spec.Prepare(bindings)
	if err != nil {
		return resources.Config{}, resources.Bindings{}, err
	}
	c.MySQL = prepared.MySQL[bindings.Database]
	c.Redis = prepared.Redis[bindings.SessionRedis]
	return prepared, bindings, nil
}
