package monitoring

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type reportLog struct {
	failure   error
	invalid   int
	snapshots []model.Snapshot
}

func (a *reportLog) Snapshot(_ context.Context, _ string, snapshot model.Snapshot) error {
	if a.failure != nil {
		return a.failure
	}
	a.snapshots = append(a.snapshots, snapshot)
	return nil
}

func (a *reportLog) Local(_ context.Context, kind, _ string, _ any) error {
	if kind == "app.error" {
		a.invalid++
	}
	return nil
}

func TestReceiverKeepsOnlyCurrentSessionAndNewerRecords(t *testing.T) {
	config := model.Configuration{Devices: []model.Device{{
		ID: "d", Communication: []model.Communication{{
			ID: "c", Properties: []model.Property{{ID: "p"}},
		}},
	}}}
	gateway := New("g", 1, config)
	log := &reportLog{}
	receiver := NewReceiver(log, time.Second)
	gateway.Connection("current", "online")

	zero := 0.0
	first := model.Sample{DeviceID: "d", PropertyID: "p", Timestamp: 10, Value: &zero}
	bad := model.Sample{DeviceID: "d", PropertyID: "p", Timestamp: 10, Code: "TIMEOUT"}
	receiver.Records(t.Context(), gateway, "current", "duplicate", 20, []model.Sample{first, bad})
	if log.invalid != 1 || len(gateway.latest) != 0 {
		t.Fatal("invalid batch must be audited without applying any records")
	}
	receiver.Records(t.Context(), gateway, "current", "ok", 21, []model.Sample{first})
	receiver.Records(t.Context(), gateway, "current", "same-time", 22, []model.Sample{bad})
	bad.Timestamp++
	receiver.Records(t.Context(), gateway, "old-session", "later", 23, []model.Sample{bad})
	latest := gateway.latest[first.Key()]
	if latest.Value == nil || *latest.Value != 0 || latest.ReportedAt != 21 {
		t.Fatalf("expected the current session's zero value, got %+v", latest)
	}

	receiver.Records(t.Context(), gateway, "current", "error", 24, []model.Sample{bad})
	latest = gateway.latest[first.Key()]
	if latest.Value != nil || latest.Code != "TIMEOUT" || latest.ReportedAt != 24 {
		t.Fatalf("newer error must replace the entire sample: %+v", latest)
	}
	gateway.SetConfig(2, model.Configuration{})
	receiver.Records(t.Context(), gateway, "current", "deleted", 25, []model.Sample{first})
	if len(gateway.latest) != 0 {
		t.Fatal("deleted properties must be removed from the projection")
	}
}

func TestReceiverAuditsSnapshotsBeforeReplacingProjection(t *testing.T) {
	config := model.Configuration{Devices: []model.Device{{
		ID: "d", Communication: []model.Communication{{ID: "c"}},
	}}}
	gateway := New("g", 1, config)
	log := &reportLog{failure: errors.New("storage failure")}
	receiver := NewReceiver(log, time.Second)
	gateway.Connection("current", "online")

	ok := model.State{Status: "OK", Timestamp: 1}
	issue := model.State{Status: "TIMEOUT", Timestamp: 1}
	snapshot := model.Snapshot{Timestamp: 10, Status: model.Runtime{
		Storage: model.Storage{Config: ok, Collection: ok},
		ConnectionIssues: []model.Issue{
			{DeviceID: "z", CommunicationID: "old", State: issue},
			{DeviceID: "d", CommunicationID: "c", State: issue},
		},
	}}
	if err := receiver.Snapshot(t.Context(), gateway, "current", snapshot); !errors.Is(err, log.failure) || gateway.Status().Runtime != nil {
		t.Fatalf("audit failure must leave projection empty: %v", err)
	}
	log.failure = nil
	if err := receiver.Snapshot(t.Context(), gateway, "current", snapshot); err != nil {
		t.Fatal(err)
	}
	issues := log.snapshots[0].Status.ConnectionIssues
	if len(issues) != 2 || issues[0].DeviceID != "d" || snapshot.Status.ConnectionIssues[0].DeviceID != "z" {
		t.Fatal("audit must retain all issues in canonical order, without mutating input")
	}
	if runtime := gateway.Status().Runtime; len(runtime.Status.ConnectionIssues) != 1 || runtime.Status.ConnectionIssues[0].DeviceID != "d" {
		t.Fatalf("projection must only expose issues from the published configuration: %+v", runtime)
	}
	snapshot.Timestamp--
	if err := receiver.Snapshot(t.Context(), gateway, "current", snapshot); err != nil {
		t.Fatal(err)
	}
	if len(log.snapshots) != 2 || gateway.Status().Runtime.Timestamp != 10 {
		t.Fatal("an older snapshot must be audited without replacing the projection")
	}
	snapshot.Status.Storage.Config.Timestamp = 0
	if err := receiver.Snapshot(t.Context(), gateway, "current", snapshot); !errors.Is(err, ErrInvalidSnapshot) || len(log.snapshots) != 2 {
		t.Fatalf("invalid snapshot must be rejected before audit: %v", err)
	}
}
