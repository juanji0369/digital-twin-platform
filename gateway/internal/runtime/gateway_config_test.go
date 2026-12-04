package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/configuration"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/runtime"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type constantDriver struct{ cb drivers.Callbacks }

func (d constantDriver) PollRequest(ctx context.Context, _ model.RequestOptions, points []collection.Point) {
	d.cb.Batch(ctx, []collection.Result{points[0].Result(model.Now(), 17, "")})
}

func (constantDriver) Update([]collection.Point) {}

func (constantDriver) Close() {}

func TestConfigWriteFailureKeepsPollingWithoutRetry(t *testing.T) {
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
		"MODBUS_TCP": func(_ context.Context, _ model.ConnectionOptions, _ []collection.Point, cb drivers.Callbacks) (drivers.Driver, error) {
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
	time.Sleep(30 * time.Millisecond)
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected persistence retry: %v", err)
	}
	if err := g.ApplyConfig(ctx, c, 3); err != nil {
		t.Fatal(err)
	}
	loaded, v, err := configuration.Load(dir, "g")
	if err != nil || v != 3 || len(loaded.Devices) != 1 {
		t.Fatalf("reload: %d %v", v, err)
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

func (testReports) SendSnapshot(context.Context, *pb.StatusReportReq) error { return nil }

func (testReports) FinishSamples(context.Context, []*pb.CollectionReportReq) error { return nil }

type gatedPollDriver struct {
	cb      drivers.Callbacks
	started chan<- struct{}
	release <-chan struct{}
}

func (d gatedPollDriver) PollRequest(ctx context.Context, request model.RequestOptions, points []collection.Point) {
	select {
	case d.started <- struct{}{}:
	case <-ctx.Done():
		return
	}
	select {
	case <-d.release:
		d.cb.Batch(ctx, []collection.Result{points[0].Result(model.Now(), float64(request.StartAddress), "")})
	case <-ctx.Done():
	}
}

func (gatedPollDriver) Close() {}

func TestInFlightPollKeepsVersionAcrossConfigUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		tasks := scheduler.New(ctx, 1)
		defer func() { cancel(); tasks.Wait() }()

		started := make(chan struct{}, 1)
		release := make(chan struct{})
		opened := 0
		g := runtime.New(ctx, runtime.Options{ConfigDir: t.TempDir()}, tasks, map[string]drivers.Constructor{
			"MODBUS_TCP": func(_ context.Context, _ model.ConnectionOptions, _ []collection.Point, cb drivers.Callbacks) (drivers.Driver, error) {
				opened++
				return gatedPollDriver{cb: cb, started: started, release: release}, nil
			},
		})
		reports := make(testReports, 2)
		g.Reports = reports

		cfg := configuration.Empty("g")
		cfg.ReportInterval = 50
		cfg.Devices = []model.Device{{
			ID: "d",
			Communication: []model.Communication{{
				ID:       "MODBUS_TCP:localhost:502",
				Protocol: "MODBUS_TCP",
				Config:   json.RawMessage(`{"host":"localhost","port":502,"timeout":1000}`),
				Requests: []model.CollectionRequest{{
					ID:               "read",
					SamplingInterval: 100,
					Config:           json.RawMessage(`{"slaveId":1,"functionCode":3,"startAddress":1,"quantity":1}`),
					Properties: []model.Property{{
						ID:     "p",
						Config: json.RawMessage(`{"offset":0,"dataType":"int16","byteOrder":"AB"}`),
					}},
				}},
			}},
		}}
		if err := g.ApplyConfig(ctx, cfg, 1); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		select {
		case <-started:
		default:
			t.Fatal("旧版本的轮询未启动")
		}

		// 保持同一连接和采样周期，只修改请求地址。新配置生效后再放行第一次轮询。
		request := &cfg.Devices[0].Communication[0].Requests[0]
		request.Config = json.RawMessage(`{"slaveId":1,"functionCode":3,"startAddress":2,"quantity":1}`)
		if err := g.ApplyConfig(ctx, cfg, 2); err != nil {
			t.Fatal(err)
		}
		if opened != 1 {
			t.Fatalf("配置更新后共创建了 %d 个连接，期望 1 个", opened)
		}
		close(release)
		synctest.Wait()

		assertReport := func(version uint64, value float32) {
			t.Helper()
			select {
			case report := <-reports:
				if report.Version != version || len(report.Devices) != 1 || len(report.Devices[0].Samples) != 1 ||
					report.Devices[0].Samples[0].GetValue() != value {
					t.Fatalf("期望版本 %d、值 %v 的采集上报，实际为 %v", version, value, report)
				}
			default:
				t.Fatalf("未收到版本 %d 的采集上报", version)
			}
		}
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()
		assertReport(1, 1)

		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		assertReport(2, 2)
	})
}

func TestRebuiltConnectionIgnoresOldStateCallback(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	tasks := scheduler.New(ctx, 1)
	defer func() { cancel(); tasks.Wait() }()

	var callbacks []drivers.Callbacks
	g := runtime.New(ctx, runtime.Options{ConfigDir: t.TempDir(), DebounceDelay: time.Hour}, tasks, map[string]drivers.Constructor{
		"MQTT": func(_ context.Context, _ model.ConnectionOptions, _ []collection.Point, cb drivers.Callbacks) (drivers.Driver, error) {
			callbacks = append(callbacks, cb)
			cb.State("OK")
			return constantDriver{cb}, nil
		},
	})
	g.Reports = make(testReports, 1)
	cfg := configuration.Empty("g")
	cfg.Devices = []model.Device{{ID: "d", Communication: []model.Communication{{
		ID: "MQTT:tcp://broker:1883:gateway", Protocol: "MQTT",
		Subscriptions: []model.Property{{ID: "p", Config: json.RawMessage(`{"topic":"sensor","payloadType":"json","valuePath":"$.value"}`)}},
	}}}}
	comm := &cfg.Devices[0].Communication[0]
	comm.Config = json.RawMessage(`{"broker":"tcp://broker:1883","clientId":"gateway","timeout":1000}`)
	if err := g.ApplyConfig(ctx, cfg, 1); err != nil {
		t.Fatal(err)
	}
	// 修改认证会重建会话，通信 ID 仍相同。
	comm.Config = json.RawMessage(`{"broker":"tcp://broker:1883","clientId":"gateway","timeout":1000,"username":"sensor"}`)
	if err := g.ApplyConfig(ctx, cfg, 2); err != nil {
		t.Fatal(err)
	}
	if len(callbacks) != 2 {
		t.Fatalf("驱动创建次数 = %d，期望 2", len(callbacks))
	}
	callbacks[0].State("CONNECTION_ERROR")
	if s := g.Snapshot(); s.Version != 2 || s.Status.ConnectionTotal != 1 || len(s.Status.ConnectionIssues) != 0 {
		t.Fatalf("旧驱动的迟到故障影响了新连接: %+v", s)
	}
	callbacks[1].State("TIMEOUT")
	callbacks[0].State("OK")
	if issues := g.Snapshot().Status.ConnectionIssues; len(issues) != 1 || issues[0].Status != "TIMEOUT" {
		t.Fatalf("新驱动的故障应保留: %+v", issues)
	}
}

func TestTCPServerRulesOnlyCountProperties(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	tasks := scheduler.New(ctx, 1)
	defer func() { cancel(); tasks.Wait() }()
	g := runtime.New(ctx, runtime.Options{ConfigDir: t.TempDir(), DebounceDelay: time.Hour}, tasks, map[string]drivers.Constructor{
		"TCP": func(_ context.Context, _ model.ConnectionOptions, _ []collection.Point, cb drivers.Callbacks) (drivers.Driver, error) {
			cb.State("CONNECTION_ERROR")
			return nil, errors.New("listener unavailable")
		},
	})
	g.Reports = make(testReports, 1)
	cfg := configuration.Empty("g")
	cfg.Devices = []model.Device{{ID: "d", Communication: []model.Communication{{
		ID: "TCP:127.0.0.1", Protocol: "TCP", Config: json.RawMessage(`{"deviceIp":"127.0.0.1","framing":{"mode":"fixedLength","frameLength":2,"maxFrameLength":2}}`),
		Subscriptions: []model.Property{{ID: "p", Config: json.RawMessage(`{"byteFrom":0,"byteTo":2,"dataType":"uint16","byteOrder":"AB"}`)}},
	}}}}
	if err := g.ApplyConfig(ctx, cfg, 1); err != nil {
		t.Fatal(err)
	}
	s := g.Snapshot().Status
	if s.DeviceTotal != 1 || s.PropertyTotal != 1 || s.ConnectionTotal != 0 || len(s.ConnectionIssues) != 0 {
		t.Fatal(s)
	}
}
