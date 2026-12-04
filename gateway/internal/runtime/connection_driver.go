package runtime

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
)

func (g *Gateway) openConnection(id string, co *connection) {
	state := func(code string) {
		if co.Protocol != "TCP" {
			g.status.Connection(co.ctx, id, co.DeviceID, code)
		}
	}
	build := g.driverConstructors[co.Protocol]
	if build == nil {
		state("CONNECTION_ERROR")
		return
	}
	// 各种协议通过相同的回调交付连接状态和采集结果，运行时统一处理。
	driver, err := build(co.ctx, co.Options, co.Subscriptions, drivers.Callbacks{
		State: state,
		Batch: g.accept,
	})
	if err != nil {
		slog.Warn("设备连接初始化失败", "error", err, "communication", id, "protocol", co.Protocol)
		state("CONNECTION_ERROR")
		return
	}
	co.driver = driver
}

func requestTaskID(device, communication, request string) string {
	raw, _ := json.Marshal([3]string{device, communication, request})
	return "poll:" + string(raw)
}

func (g *Gateway) schedulePolls(id string, co *connection) {
	if driver, ok := co.driver.(drivers.RequestPoller); ok {
		for key, r := range co.Requests {
			interval := time.Duration(r.Options.SamplingInterval) * time.Millisecond
			task := scheduler.Task{ID: requestTaskID(co.DeviceID, id, key), Connection: id, Interval: interval, Run: func(ctx context.Context) {
				requestCtx, cancel := context.WithCancel(ctx)
				stop := context.AfterFunc(co.ctx, cancel)
				defer stop()
				defer cancel()
				driver.PollRequest(requestCtx, r.Options, r.Points)
			}}
			g.scheduler.SchedulePoll(task)
		}
	}
}

func (g *Gateway) retryConnections(ctx context.Context) {
	ticker := time.NewTicker(g.retry)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		// 与配置应用串行，避免重试为刚移除的连接重新创建驱动或任务。
		g.configMu.Lock()
		if ctx.Err() == nil && !g.stopping.Load() {
			for id, co := range g.connections {
				if co.driver != nil {
					continue
				}
				g.openConnection(id, co)
				if co.driver == nil {
					continue
				}
				g.schedulePolls(id, co)
			}
		}
		g.configMu.Unlock()
	}
}
