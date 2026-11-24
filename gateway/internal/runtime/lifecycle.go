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
	// 本地配置校验失败时以空配置启动，等待平台重新下发。
	if err != nil {
		readErr = fmt.Errorf("%w: %v", configuration.ErrInvalid, err)
		cfg = configuration.Empty(g.id)
		version = 0
		plans = nil
	}
	// 恢复配置后再打开历史库并启动连接重试。文件读取结果单独反映在配置存储状态上。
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
	// 设备先停止产生新结果，再等待调度任务退出，最后交付剩余上报。
	g.stopDevices()
	g.retries.Wait()
	g.scheduler.Shutdown(ctx)
	g.reportCollection(ctx)
	g.finishStates(ctx)
}

// Close 在平台查询和配置同步退出后释放连接与历史库。
func (g *Gateway) Close(ctx context.Context) {
	// 关闭每个驱动并等待其后台读取结束，再集中处理历史队列。
	for _, co := range g.connections {
		co.cancel()
		if co.driver != nil {
			co.driver.Close()
		}
	}
	// Drain 已等待调度任务退出，此处继续写入剩余批次，直到无进展或超时。
	for ctx.Err() == nil && g.writeBatch(ctx) {
	}
	if store := g.business.Load(); store != nil {
		store.Close()
	}
}
