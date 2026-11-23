package runtime

import (
	"context"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/configuration"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

// apply 按连接差异停用受影响的任务，保留同连接上的在途轮询及其启动参数。
func (g *Gateway) apply(c model.Configuration, version uint64, plans map[string]configuration.Plan) {
	g.configMu.Lock()
	defer g.configMu.Unlock()
	g.mu.Lock()
	g.beforeApply = g.status.Snapshot(g.version)
	g.applying = true
	g.mu.Unlock()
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
	for _, done := range waits {
		<-done
	}
	var total uint32
	for id, p := range plans {
		for i := range p.Points {
			p.Points[i].Version = version
		}
		co := g.connections[id]
		previous := map[string]drivers.Point{}
		if co == nil {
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
		if co.driver != nil {
			co.driver.Update(p.Points)
		}
		for _, point := range p.Points {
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
	countsChanged := g.status.SetTotals(uint32(len(c.Devices)), uint32(len(plans)), total)
	change := g.version != version || countsChanged
	if g.version != version {
		g.samples.Clear()
	}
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
	err := configuration.Save(g.configDir, g.config, g.version)
	g.storageResult(true, "config", configuration.ErrorCode(err, "FILE_WRITE_ERROR"), err)
	if err == nil {
		g.scheduler.Remove("config.save")
		return
	}
	g.scheduler.Schedule(scheduler.Task{ID: "config.save", Interval: g.retry, Run: func(context.Context) { g.persistCurrent() }}, g.retry)
}

func (g *Gateway) CurrentConfig() (model.Configuration, uint64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.config, g.version
}

func (g *Gateway) ApplyConfig(ctx context.Context, c model.Configuration, version uint64) error {
	plans, err := configuration.Prepare(c)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	g.apply(c, version, plans)
	g.persistCurrent()
	return nil
}
