package runtime

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/history"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/status"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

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

func TestStatusHistoryKeepsChangesWithinThrottleAndRetriesFailedBatch(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	g := &Gateway{id: "g", version: 4, scheduler: scheduler.New(ctx, 1), debounceDelay: time.Hour, stateCapacity: 2,
		status:  status.NewTracker(),
		history: history.NewBuffer(0, 8)}
	g.status.SetStorage(false, "open", "")
	path := filepath.Join(t.TempDir(), "gateway.duckdb")
	open := func() *records.Store {
		t.Helper()
		s, err := records.Open(path, map[records.Table]records.Policy{records.StatusHistory: {}})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	store := open()
	g.business.Store(store)
	g.mu.Lock()
	g.status.SetTotals(1, 0, 0)
	g.changedLocked()
	g.status.SetTotals(2, 0, 0)
	g.changedLocked()
	g.mu.Unlock()
	if len(g.pending) != 0 {
		t.Fatal("状态变化须在上报节流前分别入队")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	g.writeBatch(ctx)
	if g.Snapshot().Status.Storage.Collection.Status != "COLLECTION_DB_WRITE_ERROR" {
		t.Fatal("写入失败应保留原队首并更新存储状态")
	}
	g.mu.Lock()
	g.status.SetTotals(3, 0, 0)
	g.changedLocked()
	g.mu.Unlock()
	// 恢复后从数据库核对成功提交的两次变化，故障期间的第三次变化应被跳过。
	store = open()
	defer store.Close()
	g.business.Store(store)
	g.writeBatch(ctx)
	if g.Snapshot().Status.Storage.Collection.Status != "OK" {
		t.Fatal("重试成功后应恢复历史库状态")
	}
	result, err := store.StatusHistory(ctx, records.Filter{To: model.Now() + 1, Size: 10})
	if err != nil || result.Total != 2 {
		t.Fatalf("已提交的变更: %+v, %v", result, err)
	}
	totals := map[uint32]bool{}
	for _, row := range result.Data {
		totals[row.Status.DeviceTotal] = true
	}
	if !totals[1] || !totals[2] {
		t.Fatal("节流或重试丢失了已入队的中间状态")
	}
}
