package runtime

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

func TestStatusHistoryKeepsChangesWithinThrottleAndRetriesFailedBatch(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ok := model.State{Status: "OK", Timestamp: 1}
	g := &Gateway{id: "g", version: 4, scheduler: scheduler.New(ctx, 1), debounceDelay: time.Hour, stateCapacity: 2,
		storage: model.Storage{Config: ok, Collection: ok, Log: ok}, configFaults: map[string]string{}, collectionFaults: map[string]string{},
		statusQueue: make([]records.StatusRecord, 0, 8)}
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
	g.deviceTotal = 1
	g.changedLocked()
	g.deviceTotal = 2
	g.changedLocked()
	g.mu.Unlock()
	if len(g.statusQueue) != 2 || len(g.pending) != 0 {
		t.Fatal("状态变化须在上报节流前分别入队")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	g.writeBatch(ctx)
	if len(g.statusQueue) != 2 || g.storage.Collection.Status != "COLLECTION_DB_WRITE_ERROR" {
		t.Fatal("写入失败应保留原队首并更新存储状态")
	}
	g.mu.Lock()
	g.deviceTotal = 3
	g.changedLocked()
	g.mu.Unlock()
	if len(g.statusQueue) != 2 {
		t.Fatal("历史库故障期间不能接收新记录")
	}
	store = open()
	defer store.Close()
	g.business.Store(store)
	g.writeBatch(ctx)
	if g.storage.Collection.Status != "OK" {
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
