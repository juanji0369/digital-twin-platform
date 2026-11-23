package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/configuration"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/history"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/status"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

type constantDriver struct{}

func (constantDriver) Poll(context.Context, drivers.Point) (float64, string) { return 17, "" }
func (constantDriver) Update([]drivers.Point)                                {}
func (constantDriver) Close()                                                {}

func TestConfigWriteFailureKeepsPollingAndRetriesOffline(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	dir := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	g := &Gateway{configDir: dir, deviceCtx: ctx, scheduler: scheduler.New(ctx, 1), retry: 10 * time.Millisecond, debounceDelay: time.Hour, status: status.NewTracker(), drivers: map[string]drivers.Constructor{
		"MODBUS_TCP": func(context.Context, model.ConnectionOptions, drivers.Callbacks) (drivers.Driver, error) {
			return constantDriver{}, nil
		}},
		connections: map[string]*connection{}, active: map[string]*connection{}, samples: collection.NewBuffer(10)}
	defer func() { cancel(); g.scheduler.Wait() }()
	interval := uint32(5)
	store := false
	c := configuration.Empty("g")
	c.Devices = []model.Device{{ID: "d", GatewayID: "g", Communication: []model.Communication{{ID: "MODBUS_TCP:localhost:502", Protocol: "MODBUS_TCP", Config: json.RawMessage(`{"host":"localhost","port":502,"timeout":1000}`), Properties: []model.Property{{ID: "p", SamplingInterval: &interval, StoreHistory: &store, Config: json.RawMessage(`{"slaveId":1,"functionCode":3,"address":0,"dataType":"int16","byteOrder":"AB"}`)}}}}}}
	plans, err := configuration.Prepare(c)
	if err != nil {
		t.Fatal(err)
	}
	g.apply(c, 2, plans)
	g.persistCurrent()
	if s := g.Snapshot(); s.Version != 2 || s.Status.Storage.Config.Status != "FILE_WRITE_ERROR" {
		t.Fatalf("unexpected state after failed save: %+v", s)
	}
	until := time.Now().Add(2 * time.Second)
	for {
		g.mu.Lock()
		sample := g.samples.Take()[model.Key{Device: "d", Property: "p"}]
		g.mu.Unlock()
		if sample.Value != nil && *sample.Value == 17 {
			break
		}
		if time.Now().After(until) {
			t.Fatal("poll did not produce a sample")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err = os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	for g.Snapshot().Status.Storage.Config.Status != "OK" {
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

func TestLatePollAfterConfigurationChange(t *testing.T) {
	g := &Gateway{version: 2, samples: collection.NewBuffer(1),
		history: history.NewBuffer(4, 0), status: status.NewTracker()}
	g.status.SetStorage(false, "open", "")
	p := drivers.Point{Version: 1, Device: "d", Property: model.Property{ID: "p"}}
	old := p.Result(12, 1, "")
	p.Version = 2
	current := p.Result(11, 2, "")
	g.accept(t.Context(), []drivers.Result{current, old})
	if sample := g.samples.Take()[current.Sample.Key()]; sample.Value == nil || *sample.Value != 2 {
		t.Fatalf("late old-version result replaced the current sample: %+v", sample)
	}
	store, err := records.Open(filepath.Join(t.TempDir(), "history.duckdb"), map[records.Table]records.Policy{records.History: {}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	g.business.Store(store)
	g.writeBatch(t.Context())
	page, err := store.History(t.Context(), records.Filter{Device: "d", From: 11, To: 13, Size: 10})
	if err != nil || len(page.Data) != 2 || page.Data[0].Sample.Timestamp != 11 || page.Data[1].Sample.Timestamp != 12 {
		t.Fatalf("late poll history: %+v, %v", page, err)
	}
}
