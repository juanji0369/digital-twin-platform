package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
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
	g := &Gateway{configDir: dir, deviceCtx: ctx, life: ctx, scheduler: scheduler.New(ctx, 1), retry: 10 * time.Millisecond, debounceDelay: time.Hour, configFaults: map[string]string{}, drivers: map[string]drivers.Constructor{
		"MODBUS_TCP": func(context.Context, model.ConnectionOptions, drivers.Callbacks) (drivers.Driver, error) {
			return constantDriver{}, nil
		}},
		connections: map[string]*connection{}, active: map[string]*connection{}, issues: map[string]model.Issue{}, latest: map[model.Key]model.Sample{}, latestCapacity: 10}
	defer func() { cancel(); g.scheduler.Wait() }()
	interval := uint32(5)
	store := false
	c := emptyConfig("g")
	c.Devices = []model.Device{{ID: "d", GatewayID: "g", Communication: []model.Communication{{ID: "MODBUS_TCP:localhost:502", Protocol: "MODBUS_TCP", Config: json.RawMessage(`{"host":"localhost","port":502,"timeout":1000}`), Properties: []model.Property{{ID: "p", SamplingInterval: &interval, StoreHistory: &store, Config: json.RawMessage(`{"slaveId":1,"functionCode":3,"address":0,"dataType":"int16","byteOrder":"AB"}`)}}}}}}
	plans, err := prepare(c)
	if err != nil {
		t.Fatal(err)
	}
	g.apply(c, 2, plans)
	g.persistCurrent()
	if s := g.snapshot(); s.Version != 2 || s.Status.Storage.Config.Status != "FILE_WRITE_ERROR" {
		t.Fatalf("unexpected state after failed save: %+v", s)
	}
	until := time.Now().Add(2 * time.Second)
	for {
		g.latestMu.Lock()
		sample := g.latest[model.Key{Device: "d", Property: "p"}]
		g.latestMu.Unlock()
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
	for g.snapshot().Status.Storage.Config.Status != "OK" {
		if time.Now().After(until) {
			t.Fatal("save retry did not recover")
		}
		time.Sleep(5 * time.Millisecond)
	}
	loaded, v, err := loadConfig(dir, "g")
	if err != nil || v != 2 || len(loaded.Devices) != 1 {
		t.Fatalf("reload %v: version %d, %v", loaded, v, err)
	}
	if err = saveConfig(dir, loaded, 3); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(dir, "config.2.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old config: %v", err)
	}
}
