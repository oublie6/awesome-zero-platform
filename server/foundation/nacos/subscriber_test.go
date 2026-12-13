package nacos

import (
	"fmt"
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
