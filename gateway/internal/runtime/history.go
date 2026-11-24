package runtime

import (
	"context"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/history"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

func (g *Gateway) HistoryStore() *records.Store { return g.business.Load() }

func (g *Gateway) startHistory(open func() (*records.Store, error), archiveEvery, archiveAge time.Duration) {
	openStore := func(context.Context) {
		store, err := open()
		if err == nil {
			g.business.Store(store)
			g.scheduler.Remove("history.open")
		}
		g.storageResult(false, "open", history.ErrorCode(err, "COLLECTION_DB_OPEN_ERROR"), err)
	}
	openStore(g.deviceCtx)
	if g.business.Load() == nil {
		g.scheduler.Schedule(scheduler.Task{ID: "history.open", Interval: g.retry, Run: openStore}, g.retry)
	}
	g.scheduler.Schedule(scheduler.Task{ID: "history.write", Interval: time.Second, Run: func(ctx context.Context) {
		g.writeBatch(ctx)
	}}, time.Second)
	g.scheduler.Schedule(scheduler.Task{ID: "history.archive", Interval: archiveEvery, Run: func(ctx context.Context) {
		if store := g.business.Load(); store != nil {
			err := store.Maintain(ctx, uint64(time.Now().Add(-archiveAge).UnixMilli()))
			if ctx.Err() == nil {
				g.storageResult(false, "archive", history.ErrorCode(err, "COLLECTION_DB_WRITE_ERROR"), err)
			}
		}
	}}, archiveEvery)
}

func (g *Gateway) writeBatch(ctx context.Context) bool {
	return g.history.Flush(ctx, g.business.Load(), func(operation, code string, err error) { g.storageResult(false, operation, code, err) })
}
