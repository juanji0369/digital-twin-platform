package runtime

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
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
		rebuild := !ok || !canReuse(old.plan, p) || old.driver == nil
		for requestID := range old.plan.Requests {
			task := requestTaskID(old.plan.Device, id, requestID)
			if rebuild {
				if done := g.scheduler.Remove(task); done != nil {
					waits = append(waits, done)
				}
			} else if _, kept := p.Requests[requestID]; !kept {
				g.scheduler.FinishLastRun(task)
			}
		}
		if rebuild {
			old.cancel()
			delete(g.connections, id)
			g.mu.Lock()
			delete(g.active, id)
			g.status.RemoveConnection(id)
			g.mu.Unlock()
			if old.driver != nil {
				old.driver.Close()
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
		for i := range p.Subscriptions {
			p.Subscriptions[i].Version = version
		}
		total += uint32(len(p.Subscriptions))
		for _, r := range p.Requests {
			for i := range r.Points {
				r.Points[i].Version = version
			}
			total += uint32(len(r.Points))
		}
		co := g.connections[id]
		var previous map[string]configuration.RequestPlan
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
			previous = co.plan.Requests
			if updater, ok := co.driver.(drivers.ConnectionUpdater); ok && (co.plan.Options.Timeout != p.Options.Timeout || co.plan.Options.IdleTimeout != p.Options.IdleTimeout || co.plan.Options.KeepaliveTimeMs != p.Options.KeepaliveTimeMs) {
				updater.UpdateConnection(p.Options)
			}
			co.plan = p
		}
		if co.driver != nil {
			g.configureCollection(id, co, previous)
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

func canReuse(a, b configuration.Plan) bool {
	if a.Device != b.Device || a.Config.Protocol != b.Config.Protocol {
		return false
	}
	x, y := a.Options, b.Options
	switch a.Config.Protocol {
	case "MODBUS_TCP", "TCP_CLIENT":
		return x.Host == y.Host && x.Port == y.Port
	case "TCP":
		xp, _ := x.TCPDeviceAddress()
		yp, _ := y.TCPDeviceAddress()
		return xp == yp && x.Framing == y.Framing
	case "MQTT":
		keep := func(v uint32) uint32 {
			if v == 0 {
				return 10000
			}
			return v
		}
		return x.Broker == y.Broker && x.ClientID == y.ClientID && x.Username == y.Username && x.Password == y.Password && x.TLS == y.TLS && keep(x.KeepaliveTimeMs) == keep(y.KeepaliveTimeMs)
	case "OPC_UA":
		normalize := func(o model.ConnectionOptions) model.ConnectionOptions {
			if o.SecurityMode == "" {
				o.SecurityMode = "None"
			}
			o.SecurityMode = strings.ToLower(o.SecurityMode)
			if o.SecurityPolicy == "" {
				o.SecurityPolicy = "None"
			}
			if o.Auth.Type == "" {
				o.Auth.Type = "anonymous"
			}
			return o
		}
		x, y = normalize(x), normalize(y)
		return x.Endpoint == y.Endpoint && x.Auth == y.Auth && x.SecurityMode == y.SecurityMode && x.SecurityPolicy == y.SecurityPolicy && x.Certificate == y.Certificate && x.Key == y.Key && x.TLS.CA == y.TLS.CA && x.Timeout == y.Timeout && x.SessionTimeout == y.SessionTimeout
	}
	return false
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

func requestTaskID(device, communication, request string) string {
	raw, _ := json.Marshal([3]string{device, communication, request})
	return "poll:" + string(raw)
}
func (g *Gateway) configureCollection(id string, co *connection, previous map[string]configuration.RequestPlan) {
	plan := co.plan
	if subscriber, ok := co.driver.(drivers.PointSubscriber); ok {
		subscriber.Update(plan.Subscriptions)
	}
	if driver, ok := co.driver.(drivers.RequestPoller); ok {
		for key, r := range plan.Requests {
			interval := time.Duration(r.Options.SamplingInterval) * time.Millisecond
			task := scheduler.Task{ID: requestTaskID(plan.Device, id, key), Connection: id, Interval: interval, Run: func(ctx context.Context) {
				requestCtx, cancel := context.WithCancel(ctx)
				stop := context.AfterFunc(co.ctx, cancel)
				defer stop()
				defer cancel()
				driver.PollRequest(requestCtx, r.Options, r.Points)
			}}
			old, exists := previous[key]
			g.registerPoll(task, exists && old.Options.SamplingInterval == r.Options.SamplingInterval)
		}
	}
}
func (g *Gateway) registerPoll(task scheduler.Task, keepDeadline bool) {
	// 采集项配置兼容时保留原截止时间，仅更新下一次执行使用的闭包。
	if keepDeadline {
		g.scheduler.UpdateRun(task.ID, task.Run)
	} else {
		g.scheduler.Schedule(task, task.Interval)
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
				g.configureCollection(id, co, nil)
			}
		}
		g.configMu.Unlock()
	}
}
