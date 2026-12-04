package gatewayview

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/juanji0369/digital-twin-platform/app/internal/storage"
	"github.com/juanji0369/digital-twin-platform/internal/model"
	"github.com/juanji0369/digital-twin-platform/internal/records"
)

type historyStoreStub struct {
	samples   func(context.Context, []storage.SampleHistoryBatch) error
	snapshots func(context.Context, []records.StatusRecord) error
}

func (s historyStoreStub) WriteSamples(ctx context.Context, batches []storage.SampleHistoryBatch) error {
	return s.samples(ctx, batches)
}

func (s historyStoreStub) WriteSnapshots(ctx context.Context, snapshots []records.StatusRecord) error {
	return s.snapshots(ctx, snapshots)
}

func TestHistorySwapsAndMergesPendingSamples(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := &GatewayEvents{}
		g := New("g", 1, model.Configuration{Devices: []model.Device{{
			ID: "d", Communication: []model.Communication{{Subscriptions: []model.Property{{ID: "p"}}}},
		}}}, events)
		written := make(chan []uint64, 32)
		snapshots := make(chan uint64, 1)
		writeErrors := make(chan error, 1)
		stop := SubscribeHistory(events, historyStoreStub{
			samples: func(ctx context.Context, batches []storage.SampleHistoryBatch) error {
				if batches[0].Version == 1 {
					<-ctx.Done()
					writeErrors <- ctx.Err()
					return ctx.Err()
				}
				versions := make([]uint64, len(batches))
				for i, batch := range batches {
					versions[i] = batch.Version
				}
				written <- versions
				return nil
			},
			snapshots: func(_ context.Context, rows []records.StatusRecord) error {
				snapshots <- rows[0].Timestamp
				return nil
			},
		}, time.Second)
		defer stop()

		items := []model.Sample{{DeviceID: "d", PropertyID: "p"}}
		events.Samples.Publish(SampleBatch{Gateway: g, Version: 1, Samples: items})
		synctest.Wait()
		var want []uint64
		for version := uint64(2); version <= 33; version++ {
			want = append(want, version)
			batch := SampleBatch{Gateway: g, Version: version, Samples: items}
			if version%2 == 0 {
				events.Samples.Publish(batch)
			} else {
				events.HistoricalSamples.Publish(batch)
			}
		}
		events.HistoricalSnapshots.Publish(SnapshotReport{Gateway: g, Snapshot: model.Snapshot{Timestamp: 42}})
		synctest.Wait()
		if len(snapshots) != 1 || <-snapshots != 42 || len(written) != 0 {
			t.Fatal("样点写入阻塞期间，快照应独立写入")
		}
		time.Sleep(time.Second)
		stop()
		close(written)
		close(writeErrors)
		if got, err := <-written, <-writeErrors; !slices.Equal(got, want) || err != context.DeadlineExceeded {
			t.Fatalf("积累的样点应合并为一次调用，收到 %v，首批错误 %v", got, err)
		}
		if _, ok := <-written; ok {
			t.Fatal("一次交换产生了多次写入调用")
		}
	})
}

func TestHistoryShutdownCancelsInFlightWriteAndStopsDraining(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := &GatewayEvents{}
		g := New("g", 1, model.Configuration{}, events)
		var writes atomic.Int32
		stop := SubscribeHistory(events, historyStoreStub{
			snapshots: func(ctx context.Context, _ []records.StatusRecord) error {
				writes.Add(1)
				<-ctx.Done()
				return ctx.Err()
			},
		}, time.Second)
		events.Snapshots.Publish(SnapshotReport{Gateway: g})
		synctest.Wait()
		time.Sleep(500 * time.Millisecond)
		events.Snapshots.Publish(SnapshotReport{Gateway: g})
		events.Snapshots.Publish(SnapshotReport{Gateway: g})
		start := time.Now()
		stop()
		events.Snapshots.Publish(SnapshotReport{Gateway: g})
		if elapsed, count := time.Since(start), writes.Load(); elapsed != time.Second || count != 2 {
			t.Fatalf("应在共用停机时限后结束，耗时 %v，启动写入 %d 次", elapsed, count)
		}
	})
}
