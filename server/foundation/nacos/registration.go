package nacos

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/nacos-group/nacos-sdk-go/v2/vo"
)

type Registration struct {
	Nacos         string        `json:",optional"`
	ServiceName   string        `json:",optional"`
	Group         string        `json:",optional"`
	Cluster       string        `json:",optional"`
	AdvertiseIP   string        `json:",optional"`
	AdvertisePort uint64        `json:",optional"`
	Interval      time.Duration `json:",default=5s"`
}

func (r Registration) Enabled() bool { return r.Nacos != "" }

func (r Registration) Validate() error {
	if !r.Enabled() {
		if r.ServiceName != "" || r.AdvertiseIP != "" || r.AdvertisePort != 0 {
			return fmt.Errorf("Nacos registration reference missing")
		}
		return nil
	}
	ip := net.ParseIP(r.AdvertiseIP)
	if r.ServiceName == "" || ip == nil || ip.IsUnspecified() || r.AdvertisePort == 0 ||
		r.AdvertisePort > 65535 || r.Interval <= 0 || r.Interval > time.Minute {
		return fmt.Errorf("invalid Nacos registration")
	}
	return nil
}

type registry interface {
	RegisterInstance(vo.RegisterInstanceParam) (bool, error)
	DeregisterInstance(vo.DeregisterInstanceParam) (bool, error)
}

type Registrar struct {
	client     registry
	cfg        Registration
	ready      func(context.Context) bool
	mu         sync.Mutex
	started    bool
	closed     bool
	cancel     context.CancelFunc
	done       chan struct{}
	attempted  bool
	registered bool
	closeErr   error
}

func (c *Client) NewRegistrar(cfg Registration, ready func(context.Context) bool) (*Registrar, error) {
	if c == nil || c.naming == nil || ready == nil || !cfg.Enabled() {
		return nil, fmt.Errorf("invalid Nacos registrar")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Registrar{client: c.naming, cfg: cfg, ready: ready}, nil
}

func (r *Registrar) register() {
	r.attempted = true
	ok, err := r.client.RegisterInstance(vo.RegisterInstanceParam{
		Ip: r.cfg.AdvertiseIP, Port: r.cfg.AdvertisePort, Weight: 1,
		Enable: true, Healthy: true, Ephemeral: true,
		ServiceName: r.cfg.ServiceName, GroupName: r.cfg.Group, ClusterName: r.cfg.Cluster,
		Metadata: map[string]string{"protocol": "http"},
	})
	r.registered = err == nil && ok
}

func (r *Registrar) deregister() error {
	if !r.attempted {
		return nil
	}
	ok, err := r.client.DeregisterInstance(vo.DeregisterInstanceParam{
		Ip: r.cfg.AdvertiseIP, Port: r.cfg.AdvertisePort, Ephemeral: true,
		ServiceName: r.cfg.ServiceName, GroupName: r.cfg.Group, Cluster: r.cfg.Cluster,
	})
	if err != nil || !ok {
		return fmt.Errorf("Nacos deregistration failed")
	}
	r.attempted, r.registered = false, false
	return nil
}

// Start polls the actual listening application's readiness. SDK registration
// is ephemeral; SDK reconnect handles a registered session after outage.
func (r *Registrar) Start() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started || r.closed {
		return
	}
	r.started = true
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel, r.done = cancel, make(chan struct{})
	go func() {
		defer close(r.done)
		ticker := time.NewTicker(r.cfg.Interval)
		defer ticker.Stop()
		for {
			if ctx.Err() != nil {
				return
			}
			if r.ready(ctx) {
				if !r.registered {
					r.register()
				}
			} else {
				_ = r.deregister()
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// Close must be called before the server and SDK are stopped. Synchronous
// SDK calls have SDK-configured timeouts, not caller context cancellation.
func (r *Registrar) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		if r.started {
			r.cancel()
			<-r.done
		}
		r.closeErr = r.deregister()
	}
	return r.closeErr
}
