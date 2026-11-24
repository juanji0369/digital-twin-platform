package runtime

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/configuration"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type connection struct {
	plan   configuration.Plan
	driver drivers.Driver
	ctx    context.Context
	cancel context.CancelFunc
}

func taskID(p drivers.Point) string {
	// 用结构化的设备与功能标识生成任务键，避免拼接分隔符造成冲突。
	raw, _ := json.Marshal([2]string{p.Device, p.Property.ID})
	return "poll:" + string(raw)
}

func poll(p drivers.Point, c configuration.Plan) bool {
	// Modbus 需要网关主动读，OPC UA 可按点配置主动读或订阅。TCP 和 MQTT 由驱动接收推送。
	return c.Config.Protocol == "MODBUS_TCP" || c.Config.Protocol == "OPC_UA" && p.Options.Mode == "poll"
}

func (g *Gateway) openConnection(id string, co *connection, p configuration.Plan) {
	build := g.drivers[p.Config.Protocol]
	if build == nil {
		g.setConnection(id, co, p.Device, "CONNECTION_ERROR")
		return
	}
	// 各种协议通过相同的回调交付连接状态和采集结果，运行时统一处理。
	driver, err := build(co.ctx, p.Options, drivers.Callbacks{
		State: func(code string) { g.setConnection(id, co, p.Device, code) },
		Batch: g.accept,
	})
	if err != nil {
		slog.Warn("设备连接初始化失败", "communication", id, "protocol", p.Config.Protocol)
		g.setConnection(id, co, p.Device, "CONNECTION_ERROR")
		return
	}
	co.driver = driver
}

func (g *Gateway) schedulePoll(id string, co *connection, point drivers.Point, keepDeadline bool) {
	interval := time.Duration(*point.Property.SamplingInterval) * time.Millisecond
	driver := co.driver
	// 任务闭包持有当时的驱动和采集项。调度器用连接标识限制同一连接的并发读取。
	task := scheduler.Task{ID: taskID(point), Connection: id, Interval: interval, Run: func(ctx context.Context) {
		value, code := driver.Poll(ctx, point)
		// 只上交仍有效任务的结果，配置切换取消的轮询到此结束。
		if ctx.Err() == nil {
			g.accept(ctx, []drivers.Result{point.Result(model.Now(), value, code)})
		}
	}}
	// 采集项配置兼容时保留原截止时间，仅更新下一次执行使用的闭包。
	if keepDeadline {
		g.scheduler.UpdateRun(task.ID, task.Run)
	} else {
		g.scheduler.Schedule(task, interval)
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
		if ctx.Err() == nil {
			for id, co := range g.connections {
				if co.driver != nil {
					continue
				}
				g.openConnection(id, co, co.plan)
				if co.driver == nil {
					continue
				}
				co.driver.Update(co.plan.Points)
				for _, point := range co.plan.Points {
					if poll(point, co.plan) {
						g.schedulePoll(id, co, point, false)
					}
				}
			}
		}
		g.configMu.Unlock()
	}
}
