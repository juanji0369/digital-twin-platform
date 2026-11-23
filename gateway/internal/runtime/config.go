package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type connectionPlan struct {
	config  model.Communication
	device  string
	options model.ConnectionOptions
	points  []drivers.Point
}

func prepare(c model.Configuration) (map[string]connectionPlan, error) {
	plans := map[string]connectionPlan{}
	devices := map[string]bool{}
	for _, device := range c.Devices {
		if device.ID == "" || devices[device.ID] || len(device.Communication) == 0 {
			return nil, fmt.Errorf("设备标识重复、缺失或通信配置为空: %q", device.ID)
		}
		devices[device.ID] = true
		points := map[string]bool{}
		for _, comm := range device.Communication {
			if _, exists := plans[comm.ID]; exists || comm.ID == "" {
				return nil, fmt.Errorf("通信配置标识重复或缺失: %q", comm.ID)
			}
			o, err := model.ValidateCommunication(comm)
			if err != nil {
				return nil, err
			}
			p := connectionPlan{config: comm, device: device.ID, options: o}
			for _, property := range comm.Properties {
				if property.ID == "" || points[property.ID] {
					return nil, fmt.Errorf("功能标识重复或缺失: %q", property.ID)
				}
				points[property.ID] = true
				point, err := model.DecodeOptions[model.PointOptions](property.Config)
				if err != nil {
					return nil, err
				}
				p.points = append(p.points, drivers.Point{Device: device.ID, Property: property, Options: point})
			}
			plans[comm.ID] = p
		}
	}
	return plans, nil
}

type connection struct {
	plan   connectionPlan
	driver drivers.Driver
	ctx    context.Context
	cancel context.CancelFunc
}

func taskID(p drivers.Point) string {
	raw, _ := json.Marshal([2]string{p.Device, p.Property.ID})
	return "poll:" + string(raw)
}

func poll(p drivers.Point, c connectionPlan) bool {
	return c.config.Protocol == "MODBUS_TCP" || c.config.Protocol == "OPC_UA" && p.Options.Mode == "poll"
}

// apply 按连接差异停用受影响的任务，保留同连接上的在途轮询及其启动参数。
func (g *Gateway) apply(c model.Configuration, version uint64, plans map[string]connectionPlan) {
	g.configMu.Lock()
	defer g.configMu.Unlock()
	g.mu.Lock()
	g.beforeApply = g.snapshotLocked()
	g.applying = true
	g.mu.Unlock()
	var waits []<-chan struct{}
	for id, old := range g.connections {
		p, ok := plans[id]
		if !ok || p.device != old.plan.device || !model.SameConnection(old.plan.config, p.config) || old.driver == nil {
			old.cancel()
			delete(g.connections, id)
			g.mu.Lock()
			delete(g.active, id)
			delete(g.issues, id)
			g.mu.Unlock()
			for _, point := range old.plan.points {
				if poll(point, old.plan) {
					if done := g.scheduler.Remove(taskID(point)); done != nil {
						waits = append(waits, done)
					}
				}
			}
			if old.driver != nil {
				old.driver.Close()
			}
			continue
		}
		current := map[string]drivers.Point{}
		for _, point := range p.points {
			current[point.Property.ID] = point
		}
		for _, point := range old.plan.points {
			if next, ok := current[point.Property.ID]; poll(point, old.plan) && (!ok || !poll(next, p)) {
				if done := g.scheduler.Remove(taskID(point)); done != nil {
					waits = append(waits, done)
				}
			}
		}
	}
	for _, done := range waits {
		<-done
	}
	var total uint32
	for id, p := range plans {
		for i := range p.points {
			p.points[i].Version = version
		}
		co := g.connections[id]
		previous := map[string]drivers.Point{}
		if co == nil {
			ctx, cancel := context.WithCancel(g.deviceCtx)
			co = &connection{ctx: ctx, cancel: cancel, plan: p}
			g.connections[id] = co
			g.mu.Lock()
			g.active[id] = co
			g.issues[id] = model.Issue{DeviceID: p.device, CommunicationID: id, State: model.State{Status: "UNKNOWN", Timestamp: model.Now()}}
			g.mu.Unlock()
			g.openConnection(id, co, p)
		} else {
			for _, point := range co.plan.points {
				previous[point.Property.ID] = point
			}
			co.plan = p
		}
		if co.driver != nil {
			co.driver.Update(p.points)
		}
		for _, point := range p.points {
			total++
			if !poll(point, p) || co.driver == nil {
				continue
			}
			before, exists := previous[point.Property.ID]
			same := exists && poll(before, p) && model.SameProperty(before.Property, point.Property)
			g.schedulePoll(id, co, point, same)
		}
	}
	g.mu.Lock()
	change := g.version != version || g.connectionTotal != uint32(len(plans)) || g.propertyTotal != total || g.deviceTotal != uint32(len(c.Devices))
	if g.version != version {
		clear(g.latest)
	}
	g.version = version
	g.config = c
	g.connectionTotal = uint32(len(plans))
	g.propertyTotal = total
	g.deviceTotal = uint32(len(c.Devices))
	g.applying = false
	if change || g.dirty {
		g.changedLocked()
	}
	g.mu.Unlock()
	g.updateInterval(c.ReportInterval)
}

func (g *Gateway) openConnection(id string, co *connection, p connectionPlan) {
	build := g.drivers[p.config.Protocol]
	if build == nil {
		g.setConnection(id, co, p.device, "CONNECTION_ERROR")
		return
	}
	driver, err := build(co.ctx, p.options, drivers.Callbacks{
		State: func(code string) { g.setConnection(id, co, p.device, code) },
		Batch: g.accept,
	})
	if err != nil {
		slog.Warn("设备连接初始化失败", "communication", id, "protocol", p.config.Protocol)
		g.setConnection(id, co, p.device, "CONNECTION_ERROR")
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
				co.driver.Update(co.plan.points)
				for _, point := range co.plan.points {
					if poll(point, co.plan) {
						g.schedulePoll(id, co, point, false)
					}
				}
			}
		}
		g.configMu.Unlock()
	}
}

// 每轮重试读取当时的生效版本，避免旧任务覆盖刚发布的配置。
func (g *Gateway) persistCurrent() {
	g.configMu.Lock()
	defer g.configMu.Unlock()
	err := saveConfig(g.configDir, g.config, g.version)
	g.storageResult(true, "config", fileErrorCode(err, "FILE_WRITE_ERROR"), err)
	if err == nil {
		g.scheduler.Remove("config.save")
		return
	}
	g.scheduler.Schedule(scheduler.Task{ID: "config.save", Interval: g.retry, Run: func(context.Context) { g.persistCurrent() }}, g.retry)
}
