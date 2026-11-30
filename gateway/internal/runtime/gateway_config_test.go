package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/configuration"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/runtime"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type constantDriver struct{ cb drivers.Callbacks }

func (d constantDriver) PollRequest(ctx context.Context, _ model.RequestOptions, points []drivers.Point) {
	d.cb.Batch(ctx, []drivers.Result{points[0].Result(model.Now(), 17, "")})
}
func (constantDriver) Update([]drivers.Point) {}
func (constantDriver) Close()                 {}

func TestConfigWriteFailureKeepsPollingAndRetriesOffline(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	dir := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	tasks := scheduler.New(ctx, 1)
	defer func() { cancel(); tasks.Wait() }()
	g := runtime.New(ctx, runtime.Options{
		ConfigDir: dir, Retry: 10 * time.Millisecond,
		DebounceDelay: time.Hour,
	}, tasks, map[string]drivers.Constructor{
		"MODBUS_TCP": func(_ context.Context, _ model.ConnectionOptions, cb drivers.Callbacks) (drivers.Driver, error) {
			return constantDriver{cb}, nil
		},
	})
	reports := make(testReports, 1)
	g.Reports = reports
	interval := uint32(5)
	store := false
	c := configuration.Empty("g")
	c.ReportInterval = 10
	c.Devices = []model.Device{{ID: "d", GatewayID: "g", Communication: []model.Communication{{ID: "MODBUS_TCP:localhost:502", Protocol: "MODBUS_TCP", Config: json.RawMessage(`{"host":"localhost","port":502,"timeout":1000}`), Requests: []model.CollectionRequest{{ID: "read", SamplingInterval: interval, Config: json.RawMessage(`{"slaveId":1,"functionCode":3,"startAddress":0,"quantity":1}`), Properties: []model.Property{{ID: "p", StoreHistory: &store, Config: json.RawMessage(`{"offset":0,"dataType":"int16","byteOrder":"AB"}`)}}}}}}}}
	if err := g.ApplyConfig(ctx, c, 2); err != nil {
		t.Fatal(err)
	}
	if s := g.Snapshot(); s.Version != 2 {
		t.Fatalf("unexpected state after failed save: %+v", s)
	}
	until := time.Now().Add(2 * time.Second)
	timeout := time.NewTimer(time.Until(until))
	defer timeout.Stop()
	select {
	case report := <-reports:
		sample := report.Devices[0].Samples[0]
		if report.Version != 2 || sample.GetValue() != 17 {
			t.Fatalf("unexpected poll report: %+v", report)
		}
	case <-timeout.C:
		t.Fatal("poll did not produce a sample")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	for {
		if _, version, _ := configuration.Load(dir, "g"); version == 2 {
			break
		}
		if time.Now().After(until) {
			t.Fatal("save retry did not recover")
		}
		time.Sleep(5 * time.Millisecond)
	}
	loaded, v, err := configuration.Load(dir, "g")
	if err != nil || v != 2 || len(loaded.Devices) != 1 {
		t.Fatalf("reload %v: version %d, %v", loaded, v, err)
	}
	if err = configuration.Save(dir, loaded, 3); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(dir, "config.2.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old config: %v", err)
	}
}

type testReports chan *pb.CollectionReportReq

func (ch testReports) SendSamples(ctx context.Context, r *pb.CollectionReportReq) error {
	select {
	case ch <- r:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (testReports) SendPriority(context.Context, *pb.CollectionReportReq) error { return nil }
func (testReports) SendSnapshot(context.Context, *pb.StatusReportReq) error     { return nil }

func (testReports) FinishSamples(context.Context, []*pb.CollectionReportReq) error { return nil }
