package gatewayview

import (
	"context"
	"sync"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/storage"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

type historyStore interface {
	WriteSamples(context.Context, []storage.SampleHistoryBatch) error
	WriteSnapshots(context.Context, []records.StatusRecord) error
}

func SubscribeHistory(events *GatewayEvents, store historyStore, timeout time.Duration) func() {
	samples := storage.NewBatchWriter("samples", timeout, store.WriteSamples)
	snapshots := storage.NewBatchWriter("snapshots", timeout, store.WriteSnapshots)
	recordSamples := func(r SampleBatch) {
		id, items := r.Gateway.historySamples(r.Samples)
		if len(items) > 0 {
			samples.Append(storage.SampleHistoryBatch{GatewayID: id, Version: r.Version, Samples: items})
		}
	}
	recordSnapshot := func(r SnapshotReport) {
		snapshots.Append(records.SnapshotRecord(r.Gateway.id, r.Snapshot))
	}
	events.Samples.Subscribe(recordSamples)
	events.HistoricalSamples.Subscribe(recordSamples)
	events.Snapshots.Subscribe(recordSnapshot)
	events.HistoricalSnapshots.Subscribe(recordSnapshot)
	return sync.OnceFunc(func() {
		// 两类写入并行排空，停机等待时间不叠加。
		var workers sync.WaitGroup
		workers.Go(samples.Close)
		workers.Go(snapshots.Close)
		workers.Wait()
	})
}
