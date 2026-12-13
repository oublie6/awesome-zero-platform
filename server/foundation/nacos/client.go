package nacos

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nacos-group/nacos-sdk-go/v2/clients"
	"github.com/nacos-group/nacos-sdk-go/v2/clients/config_client"
	"github.com/nacos-group/nacos-sdk-go/v2/clients/naming_client"
	"github.com/nacos-group/nacos-sdk-go/v2/common/constant"
	"github.com/nacos-group/nacos-sdk-go/v2/vo"
)

type Server struct {
	Host     string
	Port     uint64 `json:",default=8848"`
	GrpcPort uint64 `json:",optional"`
}

type Config struct {
	Servers       []Server
	NamespaceID   string        `json:",optional"`
	UsernameEnv   string        `json:",optional"`
	PasswordEnv   string        `json:",optional"`
	TLS           bool          `json:",optional"`
	CAFile        string        `json:",optional"`
	Timeout       time.Duration `json:",default=5s"`
	Optional      bool          `json:",optional"`
	ConfigEnabled bool          `json:",optional"`
}

func (c Config) Validate() error {
	if len(c.Servers) == 0 || c.Timeout < time.Second || c.Timeout > time.Minute {
		return fmt.Errorf("invalid Nacos servers or timeout")
	}
	for _, s := range c.Servers {
		if s.Host == "" || strings.ContainsAny(s.Host, " /?#@\t\r\n") ||
			(strings.Contains(s.Host, ":") && net.ParseIP(s.Host) == nil) ||
			s.Port == 0 || s.Port > 65535 || s.GrpcPort > 65535 ||
			(s.GrpcPort == 0 && s.Port > 64535) {
			return fmt.Errorf("invalid Nacos server address")
		}
	}
	if (c.UsernameEnv == "") != (c.PasswordEnv == "") {
		return fmt.Errorf("Nacos credentials must be configured together")
	}
	for _, env := range []string{c.UsernameEnv, c.PasswordEnv} {
		if env != "" {
			if v, ok := os.LookupEnv(env); !ok || strings.TrimSpace(v) == "" {
				return fmt.Errorf("Nacos credential environment variable missing")
			}
		}
	}
	if c.CAFile != "" && !c.TLS {
		return fmt.Errorf("Nacos CA requires TLS")
	}
	return nil
}

type configKey struct {
	dataID string
	group  string
}

type Client struct {
	configMu      sync.Mutex
	configClosed  bool
	subscriptions map[configKey]*validatedSubscriber
	naming        naming_client.INamingClient
	config        config_client.IConfigClient
	dir           string
	closeOnce     sync.Once
	closeErr      error
}

func Open(ctx context.Context, cfg Config) (*Client, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "platform-core-nacos-")
	if err != nil {
		return nil, fmt.Errorf("initialize Nacos private runtime directory failed")
	}
	c := &Client{dir: dir}
	fail := func() (*Client, error) {
		_ = c.Close()
		return nil, fmt.Errorf("initialize Nacos client failed")
	}
	scheme := "http"
	if cfg.TLS {
		scheme = "https"
	}
	servers := make([]constant.ServerConfig, 0, len(cfg.Servers))
	for _, s := range cfg.Servers {
		servers = append(servers, constant.ServerConfig{
			Scheme: scheme, IpAddr: s.Host, Port: s.Port, GrpcPort: s.GrpcPort,
		})
	}
	params := func(kind string) vo.NacosClientParam {
		config := &constant.ClientConfig{
			NamespaceId:          cfg.NamespaceID,
			TimeoutMs:            uint64(cfg.Timeout.Milliseconds()),
			Username:             os.Getenv(cfg.UsernameEnv),
			Password:             os.Getenv(cfg.PasswordEnv),
			CacheDir:             filepath.Join(dir, kind, "cache"),
			LogDir:               filepath.Join(dir, kind, "log"),
			LogLevel:             "error",
			NotLoadCacheAtStart:  true,
			DisableUseSnapShot:   true,
			UpdateCacheWhenEmpty: true,
			TLSCfg: constant.TLSConfig{
				Appointed: true, Enable: cfg.TLS, CaFile: cfg.CAFile,
			},
		}
		return vo.NacosClientParam{ClientConfig: config, ServerConfigs: servers}
	}
	c.naming, err = clients.NewNamingClient(params("naming"))
	if err != nil {
		return fail()
	}
	if cfg.ConfigEnabled {
		c.config, err = clients.NewConfigClient(params("config"))
		if err != nil {
			return fail()
		}
	}
	if !cfg.Optional {
		checkCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
		defer cancel()
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for c.Ping(checkCtx) != nil {
			select {
			case <-checkCtx.Done():
				return fail()
			case <-ticker.C:
			}
		}
	}
	return c, nil
}

func (c *Client) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c == nil || c.naming == nil || !c.naming.ServerHealthy() {
		return fmt.Errorf("Nacos naming server unavailable")
	}
	return nil
}

func (c *Client) Close() error {
	if c == nil {
		return nil
	}
	c.closeOnce.Do(func() {
		c.configMu.Lock()
		c.configClosed = true
		subscriptions := c.subscriptions
		c.subscriptions = nil
		c.configMu.Unlock()
		for _, sub := range subscriptions {
			if err := sub.Close(); err != nil {
				c.closeErr = err
			}
		}
		if c.config != nil {
			c.config.CloseClient()
		}
		if c.naming != nil {
			c.naming.CloseClient()
		}
		if c.dir != "" {
			if err := os.RemoveAll(c.dir); err != nil {
				c.closeErr = fmt.Errorf("remove Nacos private runtime directory failed")
			}
		}
	})
	return c.closeErr
}
