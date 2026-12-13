package nacos

import (
	"errors"
	"fmt"
	"strings"
	"testing"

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
