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
	raw, _ := json.Marshal([2]string{p.Device, p.Property.ID})
	return "poll:" + string(raw)
}

func poll(p drivers.Point, c configuration.Plan) bool {
	return c.Config.Protocol == "MODBUS_TCP" || c.Config.Protocol == "OPC_UA" && p.Options.Mode == "poll"
}

func (g *Gateway) openConnection(id string, co *connection, p configuration.Plan) {
	build := g.drivers[p.Config.Protocol]
	if build == nil {
		g.setConnection(id, co, p.Device, "CONNECTION_ERROR")
		return
	}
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
	task := scheduler.Task{ID: taskID(point), Connection: id, Interval: interval, Run: func(ctx context.Context) {
		value, code := driver.Poll(ctx, point)
		if ctx.Err() == nil {
			g.accept(ctx, []drivers.Result{point.Result(model.Now(), value, code)})
		}
	}}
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
