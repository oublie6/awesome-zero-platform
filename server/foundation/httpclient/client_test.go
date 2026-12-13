package httpclient

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fixedResolver string

func (r fixedResolver) Resolve(context.Context) (string, error) { return string(r), nil }
func (r fixedResolver) Close() error                            { return nil }

func TestDiscoveryPreservesLogicalHostAndRejectsOtherOrigins(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "user-service" || r.URL.Path != "/user/info" || r.URL.Query().Get("id") != "7" {
			t.Errorf("wrong logical request: %s %s", r.Host, r.URL.String())
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != "hello" {
			t.Error("request body changed")
		}
		http.Redirect(w, r, "http://unrelated.invalid/", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	cfg := Config{BaseURL: "http://user-service", Timeout: time.Second, Nacos: "internal", ServiceName: "user-service",
		AllowedCIDRs: []string{"127.0.0.0/8"}, RefreshInterval: time.Second, MaxStaleness: 5 * time.Second}
	c, err := New("discovery-test", cfg, fixedResolver(strings.TrimPrefix(srv.URL, "http://")))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	req, _ := http.NewRequest(http.MethodPost, "http://user-service/user/info?id=7", strings.NewReader("hello"))
	resp, err := c.Service().DoRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect {
		t.Fatal("redirect was followed")
	}
	req, _ = http.NewRequest(http.MethodGet, "http://unrelated.invalid/", nil)
	if _, err := c.Service().DoRequest(req); err == nil {
		t.Fatal("foreign origin accepted")
	}
	cfg.AllowedCIDRs = []string{"10.0.0.0/8"}
	blocked, err := New("blocked-test", cfg, fixedResolver(strings.TrimPrefix(srv.URL, "http://")))
	if err != nil {
		t.Fatal(err)
	}
	defer blocked.Close()
	req, _ = http.NewRequest(http.MethodGet, "http://user-service/user/info?id=7", nil)
	if _, err := blocked.Service().DoRequest(req); err == nil {
		t.Fatal("disallowed endpoint accepted")
	}
}

func TestStaticHealthAndClose(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c, err := New("static-test", Config{BaseURL: srv.URL, HealthPath: "/health", Timeout: time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.Ping(context.Background()); err == nil {
		t.Fatal("closed HTTP client accepted")
	}
}
