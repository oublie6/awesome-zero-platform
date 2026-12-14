package nacos

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nacos-group/nacos-sdk-go/v2/clients/config_client"
	"github.com/nacos-group/nacos-sdk-go/v2/vo"
	configurator "github.com/zeromicro/go-zero/core/configcenter"
)

type fakeConfigReader struct {
	raw      string
	listener func(string, string, string, string)
	canceled bool
}

func (f *fakeConfigReader) GetConfig(vo.ConfigParam) (string, error) { return f.raw, nil }
func (f *fakeConfigReader) ListenConfig(p vo.ConfigParam) error {
	f.listener = p.OnChange
	return nil
}
func (f *fakeConfigReader) CancelListenConfig(vo.ConfigParam) error {
	f.canceled = true
	return nil
}

func TestSubscriberRetainsLastValidConfiguration(t *testing.T) {
	f := &fakeConfigReader{raw: "first"}
	sub := &validatedSubscriber{
		client: f, param: vo.ConfigParam{DataId: "business", Group: "g"}, value: "first",
		validate: func(raw string) bool { return raw == "first" || raw == "second" },
	}
	cc, err := configurator.NewConfigCenter[string](configurator.Config{Type: "json", Log: false}, sub)
	if err != nil {
		t.Fatal(err)
	}
	f.listener("", "g", "business", "invalid")
	if got, _ := cc.GetConfig(); got != "first" {
		t.Fatalf("invalid update accepted: %s", got)
	}
	f.listener("", "g", "business", "second")
	if got, _ := cc.GetConfig(); got != "second" {
		t.Fatalf("valid update lost: %s", got)
	}
	if err := sub.Close(); err != nil || !f.canceled {
		t.Fatal("listener not canceled")
	}
	f.listener("", "g", "business", "first")
	if got, _ := cc.GetConfig(); got != "second" {
		t.Fatal(fmt.Errorf("closed listener mutated snapshot"))
	}
}

type scriptedConfigReader struct {
	fakeConfigReader
	reads int
}

func (f *scriptedConfigReader) GetConfig(vo.ConfigParam) (string, error) {
	f.reads++
	if f.reads == 1 {
		return "", errors.New("private remote error")
	}
	if f.reads == 2 {
		return "", nil
	}
	return f.raw, nil
}

func TestInitialConfigRetriesOnlyUnavailableReads(t *testing.T) {
	type settings struct {
		Limit int
	}
	valid, err := configValidator("json", func(s settings) error {
		if s.Limit < 1 {
			return errors.New("invalid limit")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	reader := &scriptedConfigReader{fakeConfigReader: fakeConfigReader{raw: `{"Limit":2}`}}
	raw, err := readInitialConfig(reader, vo.ConfigParam{}, valid, 3, 0)
	if err != nil || raw != reader.raw || reader.reads != 3 {
		t.Fatalf("initial read did not converge: reads=%d err=%v", reader.reads, err)
	}
	reader.raw = `{"Limit":0}`
	if _, err := readInitialConfig(reader, vo.ConfigParam{}, valid, 5, 0); err == nil ||
		!strings.Contains(err.Error(), "failed validation") || reader.reads != 4 {
		t.Fatal("invalid nonempty config was retried or accepted")
	}
	reader.reads = 0
	if _, err := readInitialConfig(reader, vo.ConfigParam{}, valid, 1, 0); err == nil ||
		strings.Contains(err.Error(), "private remote error") {
		t.Fatal("remote error was accepted or exposed")
	}
}

func TestConfigValidatorMatchesRawStringSemantics(t *testing.T) {
	valid, err := configValidator("json", func(s string) error {
		if s != "ready" {
			return errors.New("invalid setting")
		}
		return nil
	})
	if err != nil || !valid("ready") || valid(`"ready"`) || valid("") {
		t.Fatal("raw string validation does not match go-zero")
	}
}

type scheduledReader struct {
	get    func(vo.ConfigParam) (string, error)
	listen func(vo.ConfigParam) error
	cancel func(vo.ConfigParam) error
}

func (r scheduledReader) GetConfig(p vo.ConfigParam) (string, error) { return r.get(p) }
func (r scheduledReader) ListenConfig(p vo.ConfigParam) error        { return r.listen(p) }
func (r scheduledReader) CancelListenConfig(p vo.ConfigParam) error  { return r.cancel(p) }

func TestCatchupReadCannotOverwriteWatch(t *testing.T) {
	for _, update := range []string{"v2", "invalid", "v0"} {
		t.Run(update, func(t *testing.T) {
			var callback func(string, string, string, string)
			r := scheduledReader{
				listen: func(p vo.ConfigParam) error { callback = p.OnChange; return nil },
				get: func(vo.ConfigParam) (string, error) {
					callback("", "", "", update)
					return "v1", nil
				},
				cancel: func(vo.ConfigParam) error { return nil },
			}
			s := &validatedSubscriber{client: r, value: "v0", validate: func(raw string) bool { return raw != "invalid" }}
			defer s.Close()
			if err := s.AddListener(func() {}); err != nil {
				t.Fatal(err)
			}
			want := update
			if update == "invalid" {
				want = "v0"
			}
			if got, _ := s.Value(); got != want {
				t.Fatalf("catch-up overwrote observation: want %s got %s", want, got)
			}
		})
	}
}

func TestCloseWaitsForSubscriptionInstallation(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var active atomic.Bool
	r := scheduledReader{
		listen: func(vo.ConfigParam) error { close(entered); <-release; active.Store(true); return nil },
		get:    func(vo.ConfigParam) (string, error) { return "v1", nil },
		cancel: func(vo.ConfigParam) error { active.Store(false); return nil },
	}
	s := &validatedSubscriber{client: r, value: "v0", validate: func(string) bool { return true }}
	startDone, closeDone := make(chan error, 1), make(chan error, 1)
	go func() { startDone <- s.AddListener(func() {}) }()
	<-entered
	go func() { closeDone <- s.Close() }()
	close(release)
	if err := <-startDone; err != nil {
		t.Fatal(err)
	}
	if err := <-closeDone; err != nil || active.Load() {
		t.Fatal("subscription remained installed")
	}
}

func TestValidatorCanCloseSubscription(t *testing.T) {
	f := &fakeConfigReader{raw: "v1"}
	s := &validatedSubscriber{client: f, value: "v1"}
	s.validate = func(raw string) bool {
		if raw == "stop" {
			if err := s.Close(); err != nil {
				t.Error(err)
			}
			return false
		}
		return true
	}
	if err := s.AddListener(func() {}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		f.listener("", "", "", "stop")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("validator deadlocked during unsubscribe")
	}
	if _, err := s.Value(); err == nil {
		t.Fatal("subscription was not closed")
	}
}

func TestSlowValidatorCannotOverwriteNewerObservation(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	s := &validatedSubscriber{value: "v1", validate: func(raw string) bool {
		if raw == "v2" {
			close(entered)
			<-release
		}
		return true
	}}
	done := make(chan struct{})
	go func() {
		s.applyWatch("v2", func() {})
		close(done)
	}()
	<-entered
	s.applyWatch("v3", func() {})
	close(release)
	<-done
	if got, _ := s.Value(); got != "v3" {
		t.Fatalf("stale observation published: %s", got)
	}
}

type lifecycleConfigSDK struct {
	config_client.IConfigClient
	fakeConfigReader
}

// Forward the exercised methods explicitly to avoid ambiguous selectors
// between the SDK interface and the embedded fake.
func (f *lifecycleConfigSDK) GetConfig(p vo.ConfigParam) (string, error) {
	return f.fakeConfigReader.GetConfig(p)
}

func (f *lifecycleConfigSDK) ListenConfig(p vo.ConfigParam) error {
	return f.fakeConfigReader.ListenConfig(p)
}

func (f *lifecycleConfigSDK) CancelListenConfig(p vo.ConfigParam) error {
	return f.fakeConfigReader.CancelListenConfig(p)
}

func (f *lifecycleConfigSDK) CloseClient() {}

var _ config_client.IConfigClient = (*lifecycleConfigSDK)(nil)

func TestPublicValidatorCanUnsubscribe(t *testing.T) {
	f := &lifecycleConfigSDK{fakeConfigReader: fakeConfigReader{raw: "v1"}}
	c := &Client{config: f}
	var unsubscribe func() error
	_, stop, err := NewConfigCenter[string](c, "id", "g", "json", func(raw string) error {
		if raw == "stop" {
			if err := unsubscribe(); err != nil {
				return err
			}
			return errors.New("stop watching")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	unsubscribe = stop
	done := make(chan struct{})
	go func() {
		f.listener("", "g", "id", "stop")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("public validator deadlocked in unsubscribe")
	}
	next, closeNext, err := NewConfigCenter[string](c, "id", "g", "json", func(string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer closeNext()
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	f.listener("", "g", "id", "v2")
	if got, _ := next.GetConfig(); got != "v2" {
		t.Fatal("old unsubscribe canceled replacement")
	}
}

func TestSlowValidFollowedByInvalidKeepsLastGood(t *testing.T) {
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	s := &validatedSubscriber{value: "v1", validate: func(raw string) bool {
		if raw == "v2" {
			close(entered)
			<-release
		}
		return raw != "invalid"
	}}
	go func() {
		s.applyWatch("v2", func() {})
		close(done)
	}()
	<-entered
	s.applyWatch("invalid", func() {})
	close(release)
	<-done
	if got, _ := s.Value(); got != "v2" {
		t.Fatalf("last valid observation lost: %q", got)
	}
}

func TestInstallValidFollowedByInvalidKeepsLastGood(t *testing.T) {
	reader := scheduledReader{
		listen: func(p vo.ConfigParam) error {
			p.OnChange("", "", "", "v2")
			p.OnChange("", "", "", "invalid")
			return nil
		},
		get:    func(vo.ConfigParam) (string, error) { return "v1", nil },
		cancel: func(vo.ConfigParam) error { return nil },
	}
	s := &validatedSubscriber{client: reader, value: "v1", validate: func(raw string) bool { return raw != "invalid" }}
	defer s.Close()
	if err := s.AddListener(func() {}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Value(); got != "v2" {
		t.Fatalf("last valid installation observation lost: %q", got)
	}
}

func TestInstallOverflowFailsAndCancels(t *testing.T) {
	canceled := false
	reader := scheduledReader{
		listen: func(p vo.ConfigParam) error {
			for i := 0; i <= maxInstallEvents; i++ {
				p.OnChange("", "", "", "v2")
			}
			return nil
		},
		get:    func(vo.ConfigParam) (string, error) { return "v1", nil },
		cancel: func(vo.ConfigParam) error { canceled = true; return nil },
	}
	s := &validatedSubscriber{client: reader, value: "v1", validate: func(string) bool { return true }}
	if err := s.AddListener(func() {}); err == nil || !canceled {
		t.Fatal("overflow must fail and cancel the subscription")
	}
}
