package nacos

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nacos-group/nacos-sdk-go/v2/model"
	"github.com/nacos-group/nacos-sdk-go/v2/vo"
)

type Discovery struct {
	ServiceName     string
	Group           string
	Cluster         string
	RefreshInterval time.Duration
	MaxStaleness    time.Duration
}

type serviceReader interface {
	GetService(vo.GetServiceParam) (model.Service, error)
	ServerHealthy() bool
}

type endpoint struct {
	address string
	weight  float64
}

type snapshot struct {
	expires   time.Time
	endpoints []endpoint
}

type Resolver struct {
	reader    serviceReader
	cfg       Discovery
	current   atomic.Pointer[snapshot]
	cancel    context.CancelFunc
	done      chan struct{}
	closeOnce sync.Once
}

func (c *Client) NewResolver(cfg Discovery) (*Resolver, error) {
	if c == nil || c.naming == nil {
		return nil, fmt.Errorf("Nacos client unavailable")
	}
	return newResolver(c.naming, cfg)
}

func newResolver(reader serviceReader, cfg Discovery) (*Resolver, error) {
	if cfg.ServiceName == "" || cfg.RefreshInterval <= 0 || cfg.MaxStaleness <= cfg.RefreshInterval ||
		cfg.MaxStaleness > 5*time.Minute {
		return nil, fmt.Errorf("invalid Nacos discovery configuration")
	}
	r := &Resolver{reader: reader, cfg: cfg, done: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	// One worker per configured service, never one RPC per HTTP request.
	r.refresh()
	go func() {
		defer close(r.done)
		ticker := time.NewTicker(cfg.RefreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				r.refresh()
			}
		}
	}()
	return r, nil
}

func (r *Resolver) refresh() {
	if !r.reader.ServerHealthy() {
		r.current.Store(nil)
		return
	}
	param := vo.GetServiceParam{ServiceName: r.cfg.ServiceName, GroupName: r.cfg.Group}
	if r.cfg.Cluster != "" {
		param.Clusters = []string{r.cfg.Cluster}
	}
	service, err := r.reader.GetService(param)
	if err != nil || !r.reader.ServerHealthy() {
		r.current.Store(nil)
		return
	}
	now := time.Now()
	// The SDK may return its cached service. Do not renew a stale snapshot
	// using our own polling time. Require the actual server refresh timestamp.
	last := time.UnixMilli(int64(service.LastRefTime))
	if service.LastRefTime == 0 || last.After(now.Add(5*time.Second)) || !last.Add(r.cfg.MaxStaleness).After(now) {
		r.current.Store(nil)
		return
	}
	s := &snapshot{expires: last.Add(r.cfg.MaxStaleness)}
	for _, item := range service.Hosts {
		ip, err := netip.ParseAddr(item.Ip)
		if err != nil || ip.Zone() != "" || !item.Healthy || !item.Enable ||
			item.Weight <= 0 || math.IsInf(item.Weight, 0) || math.IsNaN(item.Weight) ||
			item.Port == 0 || item.Port > 65535 ||
			(r.cfg.Cluster != "" && item.ClusterName != r.cfg.Cluster) {
			continue
		}
		s.endpoints = append(s.endpoints, endpoint{
			address: net.JoinHostPort(ip.Unmap().String(), strconv.FormatUint(item.Port, 10)),
			weight:  math.Min(item.Weight, 10000),
		})
	}
	r.current.Store(s)
}

func (r *Resolver) Resolve(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	s := r.current.Load()
	if s == nil || !s.expires.After(time.Now()) || len(s.endpoints) == 0 {
		return "", fmt.Errorf("no fresh healthy Nacos instances")
	}
	var total float64
	for _, e := range s.endpoints {
		total += e.weight
	}
	target := rand.Float64() * total
	for _, e := range s.endpoints {
		target -= e.weight
		if target < 0 {
			return e.address, nil
		}
	}
	return s.endpoints[len(s.endpoints)-1].address, nil
}

func (r *Resolver) Close() error {
	r.closeOnce.Do(func() {
		r.cancel()
		<-r.done
		r.current.Store(nil)
	})
	return nil
}
