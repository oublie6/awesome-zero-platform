package nacos

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nacos-group/nacos-sdk-go/v2/vo"
	"github.com/oublie6/awesome-zero-platform/server/foundation/httpclient"
)

func until(t *testing.T, timeout time.Duration, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("external condition did not converge")
}

func TestExternalNacosReal(t *testing.T) {
	if os.Getenv("PC_EXTERNAL_TESTS") != "1" {
		t.Skip("external integration disabled")
	}
	c, err := Open(context.Background(), Config{
		Servers: []Server{{Host: "127.0.0.1", Port: 18848, GrpcPort: 19848}},
		Timeout: 10 * time.Second, ConfigEnabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	name := fmt.Sprintf("pc-test-%d", time.Now().UnixNano())
	group := "PC_TEST"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != name || r.URL.Path != "/echo" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte("nacos-http-ok"))
	}))
	defer srv.Close()
	host, port, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	portN, err := strconv.ParseUint(port, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	var ready atomic.Bool
	reg, err := c.NewRegistrar(Registration{
		Nacos: "test", ServiceName: name, Group: group, AdvertiseIP: host,
		AdvertisePort: portN, Interval: 200 * time.Millisecond,
	}, func(context.Context) bool { return ready.Load() })
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	reg.Start()
	resolver, err := c.NewResolver(Discovery{
		ServiceName: name, Group: group, RefreshInterval: time.Second, MaxStaleness: 30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	client, err := httpclient.New(name, httpclient.Config{
		BaseURL: "http://" + name, Timeout: 5 * time.Second, Optional: true,
		Nacos: "test", ServiceName: name, Group: group, AllowedCIDRs: []string{"127.0.0.0/8"},
		RefreshInterval: time.Second, MaxStaleness: 30 * time.Second,
	}, resolver)
	if err != nil {
		_ = resolver.Close()
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := resolver.Resolve(context.Background()); err == nil {
		t.Fatal("registered before readiness")
	}
	ready.Store(true)
	until(t, 45*time.Second, func() bool {
		_, err := resolver.Resolve(context.Background())
		return err == nil
	})
	resp, err := client.Service().Do(context.Background(), http.MethodGet, "http://"+name+"/echo", nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 || string(body) != "nacos-http-ok" {
		t.Fatal("Nacos-discovered HTTP request failed")
	}
	type settings struct {
		Limit int
	}
	param := vo.ConfigParam{DataId: name, Group: group, Type: "json", Content: `{"Limit":1}`}
	if ok, err := c.config.PublishConfig(param); err != nil || !ok {
		t.Fatal("publish initial Nacos config failed")
	}
	defer c.config.DeleteConfig(param)
	// Publication acknowledgement does not establish read visibility. Verify
	// the real server exposes the exact fixture before testing the adapter.
	until(t, 20*time.Second, func() bool {
		raw, err := c.config.GetConfig(param)
		return err == nil && raw == param.Content
	})
	var rejected atomic.Bool
	center, unsubscribe, err := NewConfigCenter[settings](c, name, group, "json", func(s settings) error {
		if s.Limit < 1 {
			rejected.Store(true)
			return fmt.Errorf("invalid limit")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	if _, closeDuplicate, err := NewConfigCenter[settings](c, name, group, "json", func(settings) error { return nil }); err == nil {
		_ = closeDuplicate()
		t.Fatal("duplicate subscription accepted")
	}
	if s, err := center.GetConfig(); err != nil || s.Limit != 1 {
		t.Fatal("initial Nacos configuration did not match published value")
	}
	param.Content = `{"Limit":2}`
	if ok, err := c.config.PublishConfig(param); err != nil || !ok {
		t.Fatal("publish Nacos update failed")
	}
	until(t, 45*time.Second, func() bool {
		s, err := center.GetConfig()
		return err == nil && s.Limit == 2
	})
	param.Content = `{"Limit":0}`
	if ok, err := c.config.PublishConfig(param); err != nil || !ok {
		t.Fatal("publish invalid Nacos update failed")
	}
	until(t, 45*time.Second, rejected.Load)
	if s, err := center.GetConfig(); err != nil || s.Limit != 2 {
		t.Fatal("invalid Nacos update replaced last-good snapshot")
	}
	param.Content = `{"Limit":3}`
	if ok, err := c.config.PublishConfig(param); err != nil || !ok {
		t.Fatal("publish recovery Nacos update failed")
	}
	until(t, 45*time.Second, func() bool {
		s, err := center.GetConfig()
		return err == nil && s.Limit == 3
	})
	if err := unsubscribe(); err != nil {
		t.Fatal(err)
	}
	reopened, closeReopened, err := NewConfigCenter[settings](c, name, group, "json", func(settings) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer closeReopened()
	if s, err := reopened.GetConfig(); err != nil || s.Limit != 3 {
		t.Fatal("reopened subscription lost latest config")
	}
	if err := reg.Close(); err != nil {
		t.Fatal(err)
	}
	until(t, 45*time.Second, func() bool {
		_, err := resolver.Resolve(context.Background())
		return err != nil
	})
}
