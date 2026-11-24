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
	// 打开成功后通过原子指针把历史库发布给调度任务和平台查询流，启动和重试共用同一逻辑。
	openStore := func(context.Context) {
		store, err := open()
		if err == nil {
			g.business.Store(store)
			g.scheduler.Remove("history.open")
		}
		g.storageResult(false, "open", history.ErrorCode(err, "COLLECTION_DB_OPEN_ERROR"), err)
	}
	openStore(g.deviceCtx)
	// 打开失败时安排重试，其他运行任务仍可继续。
	if g.business.Load() == nil {
		g.scheduler.Schedule(scheduler.Task{ID: "history.open", Interval: g.retry, Run: openStore}, g.retry)
	}
	// 正常运行时每秒尝试写入待处理历史。归档使用另一个任务，周期独立配置。
	g.scheduler.Schedule(scheduler.Task{ID: "history.write", Interval: time.Second, Run: func(ctx context.Context) {
		g.writeBatch(ctx)
	}}, time.Second)
	g.scheduler.Schedule(scheduler.Task{ID: "history.archive", Interval: archiveEvery, Run: func(ctx context.Context) {
		if store := g.business.Load(); store != nil {
			// 将早于归档时间阈值的记录交给历史库维护，并由库应用保留策略。
			err := store.Maintain(ctx, uint64(time.Now().Add(-archiveAge).UnixMilli()))
			if ctx.Err() == nil {
				g.storageResult(false, "archive", history.ErrorCode(err, "COLLECTION_DB_WRITE_ERROR"), err)
			}
		}
	}}, archiveEvery)
}

func (g *Gateway) writeBatch(ctx context.Context) bool {
	// 传入当前历史库和状态回调，让采集历史、状态历史的写入故障分别登记。
	return g.history.Flush(ctx, g.business.Load(), func(operation, code string, err error) { g.storageResult(false, operation, code, err) })
}
