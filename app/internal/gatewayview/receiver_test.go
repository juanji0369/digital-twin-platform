package gatewayview

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type reportLog struct {
	failure   error
	snapshots []model.Snapshot
}

func (a *reportLog) Snapshot(_ string, snapshot model.Snapshot) error {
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
	bus := &GatewayEvents{}
	bus.TrackState()
	gateway := New("g", 1, config, bus)
	log := &reportLog{failure: errors.New("storage failure")}
	receiver := NewReceiver(bus, log)
	gateway.Connection("current", "online")

	ok := model.State{Status: "OK", Timestamp: 1}
	issue := model.State{Status: "TIMEOUT", Timestamp: 1}
	snapshot := model.Snapshot{Timestamp: 10, Version: 1, Status: model.Runtime{
		CollectionDatabase: ok.Status,
		ConnectionIssues: []model.Issue{
			{DeviceID: "z", CommunicationID: "old", State: issue},
			{DeviceID: "d", CommunicationID: "c", State: issue},
		},
	}}
	if err := receiver.Snapshot(gateway, snapshot, false); err != nil || gateway.Status().Collection != "ok" {
		t.Fatalf("audit failure must allow projection to update: %v", err)
	}
	log.failure = nil
	if err := receiver.Snapshot(gateway, snapshot, false); err != nil {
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
	if err := receiver.Snapshot(gateway, snapshot, false); err != nil {
		t.Fatal(err)
	}
	if len(log.snapshots) != 2 || gateway.snapshotAt != 10 {
		t.Fatal("an older snapshot must be audited without replacing the projection")
	}
	snapshot.Status.CollectionDatabase = ""
	if err := receiver.Snapshot(gateway, snapshot, false); !errors.Is(err, ErrInvalidSnapshot) || len(log.snapshots) != 2 {
		t.Fatalf("invalid snapshot must be rejected before audit: %v", err)
	}
}

func TestDashboardTracksOnlyConfirmedConfiguration(t *testing.T) {
	config := func(device, channel string) model.Configuration {
		return model.Configuration{Devices: []model.Device{{ID: device, Communication: []model.Communication{{ID: channel, Subscriptions: []model.Property{{ID: "p"}}}}}}}
	}
	g := New("g", 1, config("d", "c"), &GatewayEvents{})
	if got := g.Status(); got.Connections != 1 || got.BadConnections != 0 || got.UnknownConnections != 1 || got.Properties != 1 || got.BadProperties != 0 || got.UnknownProperties != 1 {
		t.Fatal("当前版本尚无快照", got)
	}
	g.Connection("s", "online")
	storage := model.State{Status: "OK"}
	snap := model.Snapshot{Timestamp: 10, Version: 1, Status: model.Runtime{DeviceTotal: 1, ConnectionTotal: 1, PropertyTotal: 1, CollectionDatabase: storage.Status}}
	g.applyRuntime(snap)
	sample := model.Sample{DeviceID: "d", PropertyID: "p", Code: "TIMEOUT"}
	batch := func(v, at uint64) { sample.Timestamp = at; g.applySamples(v, at, []model.Sample{sample}) }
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
	g.applyRuntime(snap)
	sample.DeviceID = "e"
	batch(2, 14)
	check(1, 0)
	batch(2, 16)
	check(0, 0)
	snap.Timestamp = 17
	snap.Version = 3
	g.applyRuntime(snap)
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
	if got := sample(&value, ""); *got.Value != 3 {
		t.Fatal(got)
	}
	hub.setScales("g", map[model.Key]float64{key: 2})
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

func TestStateDeltaAcrossReports(t *testing.T) {
	cfg := model.Configuration{Devices: []model.Device{{ID: "d", Communication: []model.Communication{{ID: "c", Subscriptions: []model.Property{{ID: "p"}}}}}}}
	var events []StateDelta
	bus := &GatewayEvents{}
	bus.Changes.Subscribe(func(d StateDelta) { events = append(events, d) })
	g := New("g", 1, cfg, bus)
	take := func() StateDelta {
		t.Helper()
		if len(events) != 1 || events[0].GatewayID != "g" {
			t.Fatalf("expected one gateway delta, got %+v", events)
		}
		d := events[0]
		events = nil
		return d
	}
	g.Connection("s", "online")
	if d := take(); len(d.Normal) != 1 || d.Normal[0].Before != "unknown" || d.Normal[0].After != "online" {
		t.Fatal(d)
	}
	state := model.State{Status: "OK"}
	s := model.Snapshot{Version: 1, Timestamp: 10, Status: model.Runtime{DeviceTotal: 1, ConnectionTotal: 1, PropertyTotal: 1, CollectionDatabase: state.Status}}
	g.applyRuntime(s)
	if d := take(); len(d.Normal) != 2 {
		t.Fatal(d)
	}
	batch := func(v, at uint64, code string) {
		g.applySamples(v, at, []model.Sample{{DeviceID: "d", PropertyID: "p", Timestamp: at, Code: code}})
	}
	batch(1, 11, "TIMEOUT")
	if d := take(); len(d.Issues) != 1 || d.Issues[0] != (StateChange{"property", "d", "p", "unknown", "TIMEOUT", 11}) {
		t.Fatal(d)
	}
	batch(1, 12, "TIMEOUT")
	batch(1, 13, "READ_ERROR")
	if d := take(); len(d.Issues) != 1 || d.Issues[0].Before != "TIMEOUT" || d.Issues[0].After != "READ_ERROR" {
		t.Fatal(d)
	}
	s.Version = 2
	s.Timestamp = 14
	s.Status.PropertyTotal = 5
	s.Status.CollectionDatabase = "COLLECTION_DB_WRITE_ERROR"
	g.applyRuntime(s)
	if d := take(); len(d.Issues) != 1 || d.Issues[0].Object != "storage" || d.Issues[0].ID != "collection_database" {
		t.Fatal(d)
	}
	batch(1, 15, "")
	batch(2, 15, "")
	if got := g.Status(); got.Properties != 1 || got.BadProperties != 0 || got.UnknownProperties != 1 || len(events) != 0 {
		t.Fatal(got, events)
	}
	s.Version = 1
	s.Timestamp = 16
	s.Status.PropertyTotal = 1
	s.Status.ConnectionIssues = []model.Issue{{DeviceID: "d", CommunicationID: "c", State: model.State{Status: "TIMEOUT"}}}
	g.applyRuntime(s)
	if d := take(); len(d.Issues) != 1 || len(d.Unknown) != 1 || d.Unknown[0].Before != "READ_ERROR" {
		t.Fatal(d)
	}
	s.Timestamp++
	s.Status.ConnectionIssues[0].Status = "CONNECT_ERROR"
	g.applyRuntime(s)
	if d := take(); len(d.Issues) != 1 || d.Issues[0].Before != "TIMEOUT" {
		t.Fatal(d)
	}
	s.Timestamp++
	s.Status.ConnectionIssues = nil
	g.applyRuntime(s)
	if d := take(); len(d.Normal) != 1 || d.Normal[0].Before != "CONNECT_ERROR" {
		t.Fatal(d)
	}
	batch(1, s.Timestamp, "")
	batch(1, s.Timestamp+1, "")
	if d := take(); len(d.Normal) != 1 || d.Normal[0].Object != "property" {
		t.Fatal(d)
	}
	// 同一功能迁移后等新连接的采样确认；删除旧连接不产生恢复通知。
	cfg.Devices[0].Communication[0].ID = "c2"
	g.SetConfig(2, cfg)
	for _, stale := range []uint64{0, 1} {
		s.Version = stale
		s.Status.PropertyTotal = 9
		g.applyRuntime(s)
		batch(stale, s.Timestamp+1, "TIMEOUT")
	}
	batch(2, s.Timestamp+1, "TIMEOUT")
	if got := g.Status(); got.Properties != 1 || got.BadProperties != 0 || got.UnknownProperties != 1 || len(events) != 0 {
		t.Fatal(got, events)
	}
	s.Status.PropertyTotal = 1
	s.Version = 2
	s.Timestamp += 2
	g.applyRuntime(s)
	if d := take(); len(d.Normal) != 1 || d.Normal[0].ID != "c2" || len(d.Unknown) != 1 || d.Unknown[0].ID != "p" {
		t.Fatal(d)
	}
	g.applyRuntime(s)
	g.Connection("old", "offline")
	g.Connection("s", "offline")
	if d := take(); len(d.Issues) != 1 || d.Issues[0].After != "offline" {
		t.Fatal(d)
	}
}

func TestSlowDashboardDoesNotBlockStatus(t *testing.T) {
	events := &GatewayEvents{}
	events.TrackState()
	hub := NewHub()
	hub.SubscribeEvents(events)
	cfg := model.Configuration{Devices: []model.Device{{ID: "d", Communication: []model.Communication{{ID: "c", Subscriptions: []model.Property{{ID: "p"}}}}}}}
	g := New("g", 1, cfg, events)
	g.Connection("s", "online")
	g.applyRuntime(model.Snapshot{Version: 1, Timestamp: 1, Status: model.Runtime{ConnectionTotal: 1, PropertyTotal: 1}})
	browser := hub.Connect()
	var groups []SubscriptionGroup
	if err := json.Unmarshal([]byte(`[{"gatewayId":"g","devices":[{"deviceId":"d","properties":["p"]}]}]`), &groups); err != nil {
		t.Fatal(err)
	}
	if !hub.Subscribe(browser, groups) {
		t.Fatal("订阅失败")
	}
	<-browser.Queue
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	hub.enqueue(func() { <-release })
	published := make(chan struct{})
	go func() {
		events.Samples.Publish(SampleBatch{Gateway: g, Version: 1, Timestamp: 2, Samples: []model.Sample{{Timestamp: 2, DeviceID: "d", PropertyID: "p", Code: "TIMEOUT"}}})
		close(published)
	}()
	select {
	case <-published:
	case <-time.After(time.Second):
		t.Fatal("浏览器分发阻塞了状态处理")
	}
	if s := g.Status(); s.BadProperties != 1 {
		t.Fatal(s)
	}
	close(release)
	for _, want := range []string{"snapshot", "samplesReported"} {
		select {
		case msg := <-browser.Queue:
			if msg.Type != want {
				t.Fatalf("推送 %s, 期望 %s", msg.Type, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("缺少推送 %s", want)
		}
	}

}

func TestTCPServerRuleTracksOnlyItsProperties(t *testing.T) {
	cfg := model.Configuration{Devices: []model.Device{{ID: "d", Communication: []model.Communication{
		{ID: "passive", Protocol: "TCP", Subscriptions: []model.Property{{ID: "p"}}},
		{ID: "active", Protocol: "TCP_CLIENT"},
	}}}}
	g := New("g", 1, cfg, &GatewayEvents{})
	if s := g.Status(); s.Connections != 1 || s.UnknownConnections != 1 || s.Properties != 1 || s.UnknownProperties != 1 {
		t.Errorf("首份快照前的统计有误: %+v", s)
	}
	samples := []model.Sample{{DeviceID: "d", PropertyID: "p", Timestamp: 9, Code: "DECODE_ERROR"}}
	g.applySamples(1, 9, samples)
	g.applyRuntime(model.Snapshot{Version: 1, Timestamp: 10, Status: model.Runtime{
		DeviceTotal: 1, ConnectionTotal: 1, PropertyTotal: 1,
		ConnectionIssues: []model.Issue{{DeviceID: "d", CommunicationID: "active", State: model.State{Status: "CONNECTION_ERROR"}}},
	}})
	if s := g.Status(); s.UnknownConnections != 0 || s.BadConnections != 1 || s.UnknownProperties != 1 {
		t.Errorf("首份快照确认后的统计有误: %+v", s)
	}
	g.applySamples(1, 11, samples)
	if s := g.Status(); s.UnknownProperties != 0 || s.BadProperties != 1 {
		t.Errorf("快照确认后收到的 TCP Server 样点应更新功能状态: %+v", s)
	}
}
