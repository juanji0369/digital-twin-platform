package records

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

func TestArchiveRecoveryPaginationAndDedup(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data.duckdb")
	tables := map[Table]Policy{History: {}, StatusHistory: {}, Events: {}}
	store, err := Open(path, tables)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	at := model.Now() - 1000
	value := float64(0)
	gateway := "gateway"
	sample := model.Sample{DeviceID: "device", PropertyID: "speed", Timestamp: at, Value: &value}
	if err = store.WriteHistory(ctx, []HistoryRecord{
		{ID: "c", Sample: sample, Precision: "float64"},
		{ID: "a", Sample: sample, Precision: "float32"},
		{ID: "b", Sample: model.Sample{DeviceID: "device", PropertyID: "speed", Timestamp: at, Code: "TIMEOUT"}, Precision: "float64"},
	}); err != nil {
		t.Fatal(err)
	}
	e := Event{ID: "event", Type: "gateway.status", GatewayID: &gateway, OccurredAt: at, ReceivedAt: at, Details: json.RawMessage(`{"version":1}`)}
	if err = store.AppendEvent(ctx, e); err != nil {
		t.Fatal(err)
	}
	status := StatusRecord{ID: "status", OccurredAt: at, Version: 1, Issues: []model.Issue{}, Storage: map[string]model.State{
		"configDatabase": {Status: "UNKNOWN", Timestamp: at}}, RequestID: "req", CompletedAt: at, FailureReason: "offline"}
	if err = store.WriteStatus(ctx, []StatusRecord{status}); err != nil {
		t.Fatal(err)
	}
	f := Filter{From: at - 1, To: at + 1, Size: 1, Device: "device", Properties: []string{"speed"}}
	before := readHistory(t, store, f)
	if len(before) != 3 || before[0].ID != "a" || before[1].Sample.Code != "TIMEOUT" || before[2].Sample.TransformType != "float64" || *before[0].Sample.Value != 0 {
		t.Fatalf("unexpected history %+v", before)
	}
	pending, err := store.planArchive(ctx, History, at+1)
	if err != nil || pending.ID == "" {
		t.Fatalf("pending %+v: %v", pending, err)
	}
	if _, err = os.Stat(pending.File); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("export unexpectedly exists: %v", err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path, tables)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(pending.File); err != nil {
		t.Fatal(err)
	}
	after := readHistory(t, store, f)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("archive changed history\nbefore: %+v\nafter: %+v", before, after)
	}
	page, err := store.History(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	invalid := f
	invalid.Cursor = page.NextCursor
	invalid.Properties = []string{"different"}
	if _, err = store.History(ctx, invalid); !errors.Is(err, ErrFilter) {
		t.Fatalf("expected invalid cursor, got %v", err)
	}
	if err = store.Maintain(ctx, at+1); err != nil {
		t.Fatal(err)
	}
	if err = store.AppendEvent(ctx, e); err != nil {
		t.Fatal(err)
	}
	events, err := store.Events(ctx, Filter{From: at - 1, To: at + 1, Size: 10, Gateway: gateway})
	if err != nil || len(events.Data) != 1 || events.Data[0].ID != e.ID {
		t.Fatalf("events %+v: %v", events, err)
	}
	states, err := store.StatusHistory(ctx, Filter{From: at - 1, To: at + 1, Size: 10})
	if err != nil || len(states.Data) != 1 || states.Data[0].Success || states.Data[0].Storage["configDatabase"].Status != "UNKNOWN" {
		t.Fatalf("states %+v: %v", states, err)
	}
}

func readHistory(t *testing.T, store *Store, f Filter) []HistoryRecord {
	t.Helper()
	var rows []HistoryRecord
	for i := 0; i < 5; i++ {
		page, err := store.History(context.Background(), f)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, page.Data...)
		if page.NextCursor == "" {
			return rows
		}
		if page.NextCursor == f.Cursor {
			t.Fatal("cursor did not advance")
		}
		f.Cursor = page.NextCursor
	}
	t.Fatal("unexpected number of pages")
	return nil
}

func TestRetentionAndCapacityCoverArchives(t *testing.T) {
	ctx := t.Context()
	store, err := Open(filepath.Join(t.TempDir(), "data.duckdb"), map[Table]Policy{History: {Retention: 7 * 24 * time.Hour, Limit: 4}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := model.Now()
	value := float64(1)
	times := []uint64{now - 8*dayMillis, now - 3*dayMillis, now - 2*dayMillis, now - dayMillis, now}
	for i, at := range times {
		if err = store.WriteHistory(ctx, []HistoryRecord{{ID: string(rune('a' + i)), Sample: model.Sample{
			DeviceID: "device", PropertyID: "property", Timestamp: at, Value: &value}, Precision: "float32"}}); err != nil {
			t.Fatal(err)
		}
		if i < 3 {
			j, err := store.planArchive(ctx, History, at+1)
			if err != nil {
				t.Fatal(err)
			}
			if err = store.finish(ctx, j); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = store.Maintain(ctx, now); err != nil {
		t.Fatal(err)
	}
	page, err := store.History(ctx, Filter{Device: "device", From: times[0], To: now + 1, Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Data) != 3 || page.Data[0].ID != "c" || page.Data[2].ID != "e" {
		t.Fatalf("unexpected retention result %+v", page.Data)
	}
}
