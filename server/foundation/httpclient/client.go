package httpclient

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/zeromicro/go-zero/rest/httpc"
)

// Config identifies exactly one service origin. Service discovery may replace
// the dial address, never the logical HTTP Host or TLS server identity.
type Config struct {
	BaseURL         string
	Timeout         time.Duration `json:",default=5s"`
	HealthPath      string        `json:",optional"`
	Optional        bool          `json:",optional"`
	Nacos           string        `json:",optional"`
	ServiceName     string        `json:",optional"`
	Group           string        `json:",optional"`
	Cluster         string        `json:",optional"`
	AllowedCIDRs    []string      `json:",optional"`
	MaxStaleness    time.Duration `json:",default=30s"`
	RefreshInterval time.Duration `json:",default=2s"`
}

type Resolver interface {
	Resolve(context.Context) (string, error)
	Close() error
}

func (c Config) origin() (*url.URL, error) {
	u, err := url.Parse(c.BaseURL)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") || u.Opaque != "" {
		return nil, fmt.Errorf("HTTP BaseURL must be a single http(s) origin")
	}
	return u, nil
}

func (c Config) Validate() error {
	u, err := c.origin()
	if err != nil {
		return err
	}
	if c.Timeout <= 0 || c.Timeout > time.Minute {
		return fmt.Errorf("HTTP timeout must be within (0, 1m]")
	}
	if c.HealthPath != "" {
		p, err := url.Parse(c.HealthPath)
		if err != nil || !strings.HasPrefix(c.HealthPath, "/") || strings.HasPrefix(c.HealthPath, "//") ||
			p.IsAbs() || p.Host != "" || p.Fragment != "" {
			return fmt.Errorf("HTTP health path must be relative to the configured origin")
		}
	}
	if c.Nacos == "" {
		if c.ServiceName != "" || c.Group != "" || c.Cluster != "" || len(c.AllowedCIDRs) != 0 {
			return fmt.Errorf("HTTP discovery configuration requires Nacos")
		}
		if !c.Optional && c.HealthPath == "" {
			return fmt.Errorf("required static HTTP resource needs HealthPath")
		}
		return nil
	}
	if c.ServiceName == "" || !strings.EqualFold(u.Hostname(), c.ServiceName) || u.Port() != "" ||
		len(c.AllowedCIDRs) == 0 || c.RefreshInterval <= 0 || c.MaxStaleness <= c.RefreshInterval ||
		c.MaxStaleness > 5*time.Minute {
		return fmt.Errorf("invalid HTTP discovery configuration")
	}
	for _, raw := range c.AllowedCIDRs {
		if _, err := netip.ParsePrefix(raw); err != nil {
			return fmt.Errorf("invalid discovery CIDR")
		}
	}
	return nil
}

type Client struct {
	service   httpc.Service
	http      *http.Client
	transport *originTransport
	resolver  Resolver
	config    Config
}

type originTransport struct {
	base      *url.URL
	transport *http.Transport
	resolver  Resolver
	allowed   []netip.Prefix
	closed    atomic.Bool
}

func New(name string, cfg Config, resolver Resolver) (*Client, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if (cfg.Nacos != "") != (resolver != nil) {
		return nil, fmt.Errorf("HTTP resolver does not match configuration")
	}
	u, _ := cfg.origin()
	tr := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: cfg.Timeout, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		MaxConnsPerHost:       32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   cfg.Timeout,
		ResponseHeaderTimeout: cfg.Timeout,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname()},
	}
	guard := &originTransport{base: u, transport: tr, resolver: resolver}
	for _, raw := range cfg.AllowedCIDRs {
		p, _ := netip.ParsePrefix(raw)
		guard.allowed = append(guard.allowed, p)
	}
	cli := &http.Client{
		Transport: guard,
		Timeout:   cfg.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &Client{service: httpc.NewServiceWithClient("platform-core/http/"+name, cli), http: cli, transport: guard, resolver: resolver, config: cfg}, nil
}

func (t *originTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.closed.Load() || req.URL == nil || req.URL.User != nil || req.URL.Opaque != "" ||
		req.URL.Scheme != t.base.Scheme || !strings.EqualFold(req.URL.Host, t.base.Host) ||
		(req.Host != "" && !strings.EqualFold(req.Host, t.base.Host)) {
		return nil, fmt.Errorf("HTTP target does not match configured origin")
	}
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	if t.resolver == nil {
		return t.transport.RoundTrip(req)
	}
	target, err := t.resolver.Resolve(req.Context())
	if err != nil {
		return nil, err
	}
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		return nil, fmt.Errorf("invalid discovered endpoint")
	}
	ip, err := netip.ParseAddr(host)
	n, portErr := strconv.Atoi(port)
	if err != nil || portErr != nil || n < 1 || n > 65535 || ip.Zone() != "" {
		return nil, fmt.Errorf("invalid discovered endpoint")
	}
	allowed := false
	for _, prefix := range t.allowed {
		if prefix.Contains(ip.Unmap()) {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, fmt.Errorf("discovered endpoint is outside allowed networks")
	}
	copy := req.Clone(req.Context())
	copy.URL.Host = net.JoinHostPort(ip.Unmap().String(), port)
	copy.Host = t.base.Host
	return t.transport.RoundTrip(copy)
}

func (c *Client) Service() httpc.Service {
	return c.service
}

func (c *Client) Ping(ctx context.Context) error {
	if c.transport.closed.Load() {
		return fmt.Errorf("HTTP client closed")
	}
	if c.resolver != nil {
		if _, err := c.resolver.Resolve(ctx); err != nil {
			return err
		}
	}
	if c.config.HealthPath == "" {
		return nil
	}
	u := strings.TrimSuffix(c.config.BaseURL, "/") + c.config.HealthPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("HTTP health request invalid")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("HTTP health check failed")
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, 4096)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP health check failed")
	}
	return nil
}

func (c *Client) Close() error {
	if c == nil || c.transport.closed.Swap(true) {
		return nil
	}
	c.transport.transport.CloseIdleConnections()
	if c.resolver != nil {
		return c.resolver.Close()
	}
	return nil
}
