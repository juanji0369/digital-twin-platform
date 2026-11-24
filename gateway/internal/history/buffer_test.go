package history_test

import (
	"path/filepath"
	"testing"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/history"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

func TestFlushRotatesQueuesAndRetriesOldBatchesFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.duckdb")
	open := func() *records.Store {
		t.Helper()
		store, err := records.Open(path, map[records.Table]records.Policy{
			records.History: {}, records.StatusHistory: {},
		})
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	closed := open()
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	buffer := history.NewBuffer(1, 1)
	point := drivers.Point{Device: "d", Property: model.Property{ID: "p"}}
	buffer.AddSamples([]drivers.Result{point.Result(1, 10, "")})
	buffer.AddSnapshot("g", model.Snapshot{Timestamp: 1, Version: 1})
	if committed := buffer.Flush(t.Context(), closed, func(operation, _ string, err error) {
		if err == nil {
			t.Fatalf("%s unexpectedly succeeded", operation)
		}
		if operation == "history.write" {
			buffer.AddSamples([]drivers.Result{point.Result(1, 20, "")})
			buffer.AddSnapshot("g", model.Snapshot{Timestamp: 2, Version: 2})
		}
	}); committed {
		t.Fatal("closed database committed records")
	}

	store := open()
	defer store.Close()
	flush := func() bool {
		t.Helper()
		return buffer.Flush(t.Context(), store, func(operation, _ string, err error) {
			if err != nil {
				t.Fatalf("%s: %v", operation, err)
			}
		})
	}
	check := func(wantValue float64, wantStates uint64) {
		t.Helper()
		filter := records.Filter{Device: "d", To: 3, Size: 10}
		samples, err := store.History(t.Context(), filter)
		if err != nil || len(samples.Data) != 1 || samples.Data[0].Sample.Value == nil || *samples.Data[0].Sample.Value != wantValue {
			t.Fatalf("want sample value %v, got %+v, %v", wantValue, samples, err)
		}
		states, err := store.StatusHistory(t.Context(), records.Filter{To: 3, Size: 10})
		if err != nil || uint64(len(states.Data)) != wantStates || states.Data[len(states.Data)-1].Version != wantStates {
			t.Fatalf("want %d status records in order, got %+v, %v", wantStates, states, err)
		}
	}
	if !flush() {
		t.Fatal("retry did not commit the old batches")
	}
	check(10, 1)
	if !flush() {
		t.Fatal("next flush did not commit the new batches")
	}
	check(20, 2)
	if flush() {
		t.Fatal("committed batches were kept after success")
	}
}
