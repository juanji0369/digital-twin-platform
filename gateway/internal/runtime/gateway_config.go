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

// apply 按连接差异停用受影响的任务，保留同连接上的在途轮询及其启动参数。
func (g *Gateway) apply(c model.Configuration, version uint64, plans map[string]configuration.Plan) {
	// configMu 串行化连接重配、重试和配置文件写入。mu 保护状态及实时数据，两把锁职责不同。
	g.configMu.Lock()
	defer g.configMu.Unlock()
	g.mu.Lock()
	// 应用过程中保留旧快照，避免状态接口看到新旧连接混在一起。
	g.beforeApply = g.status.Snapshot(g.version)
	g.applying = true
	g.mu.Unlock()
	// 先停用被移除或需要重建的连接，再等待已取消的轮询退出。
	var waits []<-chan struct{}
	for id, old := range g.connections {
		p, ok := plans[id]
		if !ok || p.Device != old.plan.Device || !model.SameConnection(old.plan.Config, p.Config) || old.driver == nil {
			old.cancel()
			delete(g.connections, id)
			g.mu.Lock()
			delete(g.active, id)
			g.status.RemoveConnection(id)
			g.mu.Unlock()
			for _, point := range old.plan.Points {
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
		// 保留的连接只取消已移除或改成订阅的轮询。其他已启动的轮询仍使用启动时的参数。
		current := map[string]drivers.Point{}
		for _, point := range p.Points {
			current[point.Property.ID] = point
		}
		for _, point := range old.plan.Points {
			if next, ok := current[point.Property.ID]; poll(point, old.plan) && (!ok || !poll(next, p)) {
				if done := g.scheduler.Remove(taskID(point)); done != nil {
					waits = append(waits, done)
				}
			}
		}
	}
	// 释放状态锁后再等待旧轮询退出，轮询回调仍可拿到状态锁结束处理。
	for _, done := range waits {
		<-done
	}
	// 按新计划创建或复用连接，并为后续采集绑定新版本。
	var total uint32
	for id, p := range plans {
		for i := range p.Points {
			p.Points[i].Version = version
		}
		co := g.connections[id]
		previous := map[string]drivers.Point{}
		if co == nil {
			// 新连接继承设备停机信号，也能在单独移除时通过自己的 cancel 停止。
			ctx, cancel := context.WithCancel(g.deviceCtx)
			co = &connection{ctx: ctx, cancel: cancel, plan: p}
			g.connections[id] = co
			g.mu.Lock()
			g.active[id] = co
			g.status.SetConnection(id, p.Device, "UNKNOWN")
			g.mu.Unlock()
			g.openConnection(id, co, p)
		} else {
			for _, point := range co.plan.Points {
				previous[point.Property.ID] = point
			}
			co.plan = p
		}
		// 把新采集项交给驱动，供 TCP 收包和 MQTT、OPC UA 的订阅流程读取。
		if co.driver != nil {
			co.driver.Update(p.Points)
		}
		for _, point := range p.Points {
			total++
			if !poll(point, p) || co.driver == nil {
				continue
			}
			// 同一连接上的采集项配置未变时，沿用已有调度时间，仅替换下次执行参数。
			before, exists := previous[point.Property.ID]
			same := exists && poll(before, p) && model.SameProperty(before.Property, point.Property)
			g.schedulePoll(id, co, point, same)
		}
	}
	g.mu.Lock()
	countsChanged := g.status.SetTotals(uint32(len(c.Devices)), uint32(len(plans)), total)
	// 版本切换时清空实时缓冲，已入历史队列的记录继续按原采集结果处理。
	change := g.version != version || countsChanged
	if g.version != version {
		g.samples.Clear()
	}
	// 连接和任务都处理完后，一次性发布新配置、版本和汇总状态。
	g.version = version
	g.config = c
	g.applying = false
	if change || g.dirty {
		g.changedLocked()
	}
	g.mu.Unlock()
	g.updateInterval(c.ReportInterval)
}

// 每轮重试读取当时的生效版本，避免旧任务覆盖刚发布的配置。
func (g *Gateway) persistCurrent() {
	g.configMu.Lock()
	defer g.configMu.Unlock()
	// 保存时持有配置锁，确保读取的配置和版本来自同一次生效。
	err := configuration.Save(g.configDir, g.config, g.version)
	g.storageResult(true, "config", configuration.ErrorCode(err, "FILE_WRITE_ERROR"), err)
	if err == nil {
		g.scheduler.Remove("config.save")
		return
	}
	// 写失败后由同一个任务标识安排重试，保存成功会移除这个重试任务。
	g.scheduler.Schedule(scheduler.Task{ID: "config.save", Interval: g.retry, Run: func(context.Context) { g.persistCurrent() }}, g.retry)
}

func (g *Gateway) CurrentConfig() (model.Configuration, uint64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	// 在同一次加锁期间读取配置和版本，保证增量响应可以应用到配对的基线。
	return g.config, g.version
}

func (g *Gateway) ApplyConfig(ctx context.Context, c model.Configuration, version uint64) error {
	// 准备阶段只解析和校验配置，全部通过后才修改连接和调度。
	plans, err := configuration.Prepare(c)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// 先让新配置投入采集，再尝试落盘。写入失败由保存任务重试。
	g.apply(c, version, plans)
	g.persistCurrent()
	return nil
}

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
		slog.Warn("设备连接初始化失败", "error", err, "communication", id, "protocol", p.Config.Protocol)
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
