package runtime

import (
	"context"
	"path/filepath"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/history"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

func (g *Gateway) startHistory(ctx context.Context, c config) {
	openStore := func(context.Context) {
		store, err := records.Open(filepath.Join(c.businessPath, "gateway.duckdb"), map[records.Table]records.Policy{
			records.History:       {Retention: time.Duration(c.historyDays) * 24 * time.Hour, Limit: c.historyLimit},
			records.StatusHistory: {Retention: time.Duration(c.stateDays) * 24 * time.Hour, Limit: c.stateLimit}})
		if err == nil {
			g.business.Store(store)
			g.scheduler.Remove("history.open")
		}
		g.storageResult(false, "open", history.ErrorCode(err, "COLLECTION_DB_OPEN_ERROR"), err)
	}
	openStore(ctx)
	if g.business.Load() == nil {
		g.scheduler.Schedule(scheduler.Task{ID: "history.open", Interval: g.retry, Run: openStore}, g.retry)
	}
	g.scheduler.Schedule(scheduler.Task{ID: "history.write", Interval: time.Second, Run: g.writeBatch}, time.Second)
	g.scheduler.Schedule(scheduler.Task{ID: "history.archive", Interval: c.archiveEvery, Run: func(ctx context.Context) {
		if store := g.business.Load(); store != nil {
			err := store.Maintain(ctx, uint64(time.Now().Add(-c.archiveAge).UnixMilli()))
			if ctx.Err() == nil {
				g.storageResult(false, "archive", history.ErrorCode(err, "COLLECTION_DB_WRITE_ERROR"), err)
			}
		}
	}}, c.archiveEvery)
}

func (g *Gateway) writeBatch(ctx context.Context) {
	g.history.Flush(ctx, g.business.Load(), func(operation, code string, err error) { g.storageResult(false, operation, code, err) })
}
