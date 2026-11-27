package gatewayview

import (
	"context"
	"log/slog"
	"sync"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/storage"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

// 上报回调只筛选并入队；单个写入协程按接收顺序提交，关闭时等已接收批次写完。
func SubscribeHistory(events *GatewayEvents, store *storage.Store) func() {
	queue := sync.NewCond(&sync.Mutex{})
	var pending []func() error
	var closed bool
	done := make(chan struct{})
	enqueue := func(write func() error) {
		queue.L.Lock()
		defer queue.L.Unlock()
		if !closed {
			pending = append(pending, write)
			queue.Signal()
		}
	}
	go func() {
		defer close(done)
		for {
			queue.L.Lock()
			for len(pending) == 0 && !closed {
				queue.Wait()
			}
			batch := pending
			pending = nil
			stop := closed
			queue.L.Unlock()
			for _, write := range batch {
				if err := write(); err != nil {
					slog.Error("历史写入失败", "error", err)
				}
			}
			if stop {
				return
			}
		}
	}()
	samples := func(r SampleBatch) {
		id, items := r.Gateway.historySamples(r.Samples)
		if len(items) > 0 {
			enqueue(func() error { return store.WriteSamples(context.Background(), id, r.Version, items) })
		}
	}
	snapshot := func(r SnapshotReport) {
		v := records.SnapshotRecord(r.Gateway.id, r.Snapshot)
		enqueue(func() error { return store.WriteSnapshot(context.Background(), v) })
	}
	events.Samples.Subscribe(samples)
	events.HistoricalSamples.Subscribe(samples)
	events.Snapshots.Subscribe(snapshot)
	events.HistoricalSnapshots.Subscribe(snapshot)
	return func() { queue.L.Lock(); closed = true; queue.Signal(); queue.L.Unlock(); <-done }
}
