package nacos

import (
	"context"
	"testing"
	"time"

	"github.com/nacos-group/nacos-sdk-go/v2/model"
	"github.com/nacos-group/nacos-sdk-go/v2/vo"
)

type fakeReader struct {
	healthy bool
	service model.Service
	param   vo.GetServiceParam
}

func (f *fakeReader) ServerHealthy() bool { return f.healthy }
func (f *fakeReader) GetService(p vo.GetServiceParam) (model.Service, error) {
	f.param = p
	return f.service, nil
}

func TestResolverFiltersAndExpires(t *testing.T) {
	f := &fakeReader{healthy: true, service: model.Service{
		LastRefTime: uint64(time.Now().UnixMilli()),
		Hosts: []model.Instance{
			{Ip: "10.0.0.1", Port: 8080, Weight: 1, Healthy: true, Enable: true, ClusterName: "c"},
			{Ip: "10.0.0.2", Port: 8080, Weight: 9, Healthy: false, Enable: true, ClusterName: "c"},
			{Ip: "10.0.0.3", Port: 8080, Weight: 9, Healthy: true, Enable: true, ClusterName: "other"},
		},
	}}
	r := &Resolver{reader: f, cfg: Discovery{ServiceName: "users", Group: "g", Cluster: "c", MaxStaleness: time.Minute}}
	r.refresh()
	if f.param.GroupName != "g" || f.param.ServiceName != "users" || len(f.param.Clusters) != 1 {
		t.Fatal("discovery routing scope changed")
	}
	for i := 0; i < 10; i++ {
		got, err := r.Resolve(context.Background())
		if err != nil || got != "10.0.0.1:8080" {
			t.Fatalf("unexpected endpoint %q: %v", got, err)
		}
	}
	f.service.LastRefTime = uint64(time.Now().Add(-2 * time.Minute).UnixMilli())
	r.refresh()
	if _, err := r.Resolve(context.Background()); err == nil {
		t.Fatal("stale cache accepted")
	}
	f.service.LastRefTime = uint64(time.Now().UnixMilli())
	f.healthy = false
	r.refresh()
	if _, err := r.Resolve(context.Background()); err == nil {
		t.Fatal("unhealthy registry accepted")
	}
}
