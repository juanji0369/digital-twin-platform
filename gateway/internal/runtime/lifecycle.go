package runtime

import (
	"context"
	"fmt"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/configuration"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

func (g *Gateway) Start(openHistory func() (*records.Store, error), archiveEvery, archiveAge time.Duration) uint64 {
	cfg, version, readErr := configuration.Load(g.configDir, g.id)
	plans, err := configuration.Prepare(cfg)
	if err != nil {
		readErr = fmt.Errorf("%w: %v", configuration.ErrInvalid, err)
		cfg = configuration.Empty(g.id)
		version = 0
		plans = nil
	}
	g.apply(cfg, version, plans)
	g.storageResult(true, "config", configuration.ErrorCode(readErr, "FILE_READ_ERROR"), readErr)
	g.startHistory(openHistory, archiveEvery, archiveAge)
	g.retries.Go(func() { g.retryConnections(g.deviceCtx) })
	return version
}

// Drain 在平台流仍可用时停止设备和调度，交付最后一批采集与状态。
func (g *Gateway) Drain(ctx context.Context) {
	g.mu.Lock()
	g.closing = true
	g.mu.Unlock()
	g.stopDevices()
	g.retries.Wait()
	g.scheduler.Shutdown(ctx)
	g.reportCollection(ctx)
	g.finishStates(ctx)
}

// Close 在平台查询和配置同步退出后释放连接与历史库。
func (g *Gateway) Close(ctx context.Context) {
	for _, co := range g.connections {
		co.cancel()
		if co.driver != nil {
			co.driver.Close()
		}
	}
	// 让写入协程完成当前事务，再排空已接收的剩余记录。
	for ctx.Err() == nil && g.writeBatch(ctx) {
	}
	if store := g.business.Load(); store != nil {
		store.Close()
	}
}
