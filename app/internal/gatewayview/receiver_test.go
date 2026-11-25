package gatewayview

import (
	"encoding/json"
	"math"

	"context"
	"errors"
	"testing"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type reportLog struct {
	failure   error
	snapshots []model.Snapshot
}

func (a *reportLog) Snapshot(_ context.Context, _ string, snapshot model.Snapshot) error {
	if a.failure != nil {
		return a.failure
	}
	a.snapshots = append(a.snapshots, snapshot)
	return nil
}

func TestReceiverAuditsSnapshotsBeforeReplacingProjection(t *testing.T) {
	config := model.Configuration{Devices: []model.Device{{
		ID: "d", Communication: []model.Communication{{ID: "c"}},
	}}}
	gateway := New("g", 1, config)
	log := &reportLog{failure: errors.New("storage failure")}
	receiver := NewReceiver(log)
	gateway.Connection("current", "online")

	ok := model.State{Status: "OK", Timestamp: 1}
	issue := model.State{Status: "TIMEOUT", Timestamp: 1}
	snapshot := model.Snapshot{Timestamp: 10, Status: model.Runtime{
		Storage: model.Storage{Config: ok, Collection: ok, Log: ok},
		ConnectionIssues: []model.Issue{
			{DeviceID: "z", CommunicationID: "old", State: issue},
			{DeviceID: "d", CommunicationID: "c", State: issue},
		},
	}}
	if err := receiver.Snapshot(t.Context(), gateway, "current", snapshot); err != nil || gateway.Status().Log != "ok" {
		t.Fatalf("audit failure must allow projection to update: %v", err)
	}
	log.failure = nil
	if err := receiver.Snapshot(t.Context(), gateway, "current", snapshot); err != nil {
		t.Fatal(err)
	}
	issues := log.snapshots[0].Status.ConnectionIssues
	if len(issues) != 2 || issues[0].DeviceID != "d" || snapshot.Status.ConnectionIssues[0].DeviceID != "z" {
		t.Fatal("audit must retain all issues in canonical order, without mutating input")
	}
	if gateway.Status().BadConnections != 2 {
		t.Fatal("status summary must count all reported issues")
	}
	snapshot.Timestamp--
	if err := receiver.Snapshot(t.Context(), gateway, "current", snapshot); err != nil {
		t.Fatal(err)
	}
	if len(log.snapshots) != 2 || gateway.snapshotAt != 10 {
		t.Fatal("an older snapshot must be audited without replacing the projection")
	}
	snapshot.Status.Storage.Config.Status = ""
	if err := receiver.Snapshot(t.Context(), gateway, "current", snapshot); !errors.Is(err, ErrInvalidSnapshot) || len(log.snapshots) != 2 {
		t.Fatalf("invalid snapshot must be rejected before audit: %v", err)
	}
}

func TestDashboardTracksOnlyConfirmedConfiguration(t *testing.T) {
	config := func(device, channel string) model.Configuration {
		return model.Configuration{Devices: []model.Device{{ID: device, Communication: []model.Communication{{ID: channel, Properties: []model.Property{{ID: "p"}}}}}}}
	}
	g := New("g", 1, config("d", "c"))
	g.Connection("s", "online")
	storage := model.State{Status: "OK"}
	snap := model.Snapshot{Timestamp: 10, Version: 1, Status: model.Runtime{DeviceTotal: 1, ConnectionTotal: 1, PropertyTotal: 1, Storage: model.Storage{Config: storage, Collection: storage, Log: storage}}}
	g.applyRuntime("s", snap)
	sample := model.Sample{DeviceID: "d", PropertyID: "p", Code: "TIMEOUT"}
	batch := func(v, at uint64) { g.ReportBatch(t.Context(), v, at, []model.Sample{sample}) }
	check := func(unknown, bad uint32) {
		t.Helper()
		s := g.Status()
		if s.UnknownProperties != unknown || s.BadProperties != bad {
			t.Fatalf("summary %+v; expected unknown=%d issues=%d", s, unknown, bad)
		}
	}
	batch(1, 10)
	check(1, 0)
	batch(2, 11)
	check(1, 0)
	batch(1, 11)
	check(0, 1)
	zero := 0.0
	sample.Code = ""
	sample.Value = &zero
	batch(1, 11)
	check(0, 0)
	g.SetConfig(2, config("e", "c"))
	snap.Version = 2
	snap.Timestamp = 15
	g.applyRuntime("s", snap)
	sample.DeviceID = "e"
	batch(2, 14)
	check(1, 0)
	batch(2, 16)
	check(0, 0)
	snap.Timestamp = 17
	snap.Version = 3
	g.applyRuntime("s", snap)
	batch(3, 18)
	check(1, 0)
}

func TestSubscriptionCapturesPublishedScale(t *testing.T) {
	hub := NewHub()
	b := hub.Connect()
	var groups []SubscriptionGroup
	if err := json.Unmarshal([]byte(`[{"gatewayId":"g","devices":[{"deviceId":"d","properties":["p"]}]}]`), &groups); err != nil {
		t.Fatal(err)
	}
	subscribe := func() {
		if !hub.Subscribe(b, groups) {
			t.Fatal("subscription rejected")
		}
	}
	sample := func(value *float64, code string) liveSample {
		hub.samples("g", 1, []model.Sample{{DeviceID: "d", PropertyID: "p", Value: value, Code: code, TransformType: "float64"}})
		return (<-b.Queue).Data.(SampleReport).Samples[0]
	}
	key := model.Key{Device: "d", Property: "p"}
	value := 3.0
	subscribe()
	hub.setScales("g", map[model.Key]float64{key: 2})
	if got := sample(&value, ""); *got.Value != 3 {
		t.Fatal(got)
	}
	subscribe()
	if got := sample(&value, ""); *got.Value != 6 || value != 3 {
		t.Fatal(got)
	}
	for _, tc := range []struct{ raw, want float64 }{
		{0.0625, 0.13}, {-0.0625, -0.13}, {1.4999, 3}, {-0.001, 0}, {math.MaxFloat64 / 2, math.MaxFloat64},
	} {
		got := sample(&tc.raw, "")
		if got.Value == nil || *got.Value != tc.want || math.Signbit(*got.Value) != math.Signbit(tc.want) {
			t.Fatalf("raw %g: got %+v, want %g", tc.raw, got, tc.want)
		}
	}
	maxValue := math.MaxFloat64
	if got := sample(&maxValue, ""); got.Code != "CONVERSION_ERROR" || got.Value != nil {
		t.Fatal(got)
	}
	if got := sample(nil, "TIMEOUT"); got.Code != "TIMEOUT" || got.Value != nil {
		t.Fatal(got)
	}
}
