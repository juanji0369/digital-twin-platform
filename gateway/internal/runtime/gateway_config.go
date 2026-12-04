package runtime

import (
	"context"

	"errors"
	"log/slog"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/configuration"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

// apply 按连接差异停用受影响的任务，保留同连接上的在途轮询及其启动参数。
func (g *Gateway) apply(c model.Configuration, version uint64, plans map[string]*connection) {
	g.status.BeginApply()
	// 先停用被移除或需要重建的连接，再等待已取消的轮询退出。
	var waits []<-chan struct{}
	for id, old := range g.connections {
		p, ok := plans[id]
		rebuild := !ok || old.DeviceID != p.DeviceID || !old.Options.CanReuse(p.Options)
		for requestID := range old.Requests {
			task := requestTaskID(old.DeviceID, id, requestID)
			if rebuild {
				g.scheduler.Remove(task)
			} else if _, kept := p.Requests[requestID]; !kept {
				g.scheduler.FinishLastRun(task)
			}
		}
		if rebuild {
			old.cancel()
			if done := g.scheduler.ConnectionDone(id); done != nil {
				waits = append(waits, done)
			}
			delete(g.connections, id)
			g.status.RemoveConnection(id)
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
	var total, connectionTotal uint32
	for id, p := range plans {
		if p.Protocol != "TCP" {
			connectionTotal++
		}
		total += uint32(len(p.Subscriptions))
		for _, r := range p.Requests {
			total += uint32(len(r.Points))
		}
		co := g.connections[id]
		if co == nil {
			// 新连接继承设备停机信号，也能在单独移除时通过自己的 cancel 停止。
			ctx, cancel := context.WithCancel(g.deviceCtx)
			co = p
			co.ctx, co.cancel = ctx, cancel
			g.connections[id] = co
			if p.Protocol != "TCP" {
				g.status.Connection(co.ctx, id, p.DeviceID, "UNKNOWN")
			}
			g.openConnection(id, co)
		} else {
			if updater, ok := co.driver.(drivers.ConnectionUpdater); ok && co.Options.HotSettingsChanged(p.Options) {
				updater.UpdateConnection(p.Options)
			}
			co.Options, co.Subscriptions, co.Requests = p.Options, p.Subscriptions, p.Requests
			if subscriber, ok := co.driver.(drivers.PointSubscriber); ok {
				subscriber.Update(co.Subscriptions)
			}

		}
		if co.driver != nil {
			g.schedulePolls(id, co)
		}
	}
	g.status.Commit(version, uint32(len(c.Devices)), connectionTotal, total)
	g.updateInterval(c.ReportInterval)
}

// Version returns the version committed together with the visible status snapshot.
func (g *Gateway) Version() uint64 {
	return g.status.Version()
}

func (g *Gateway) ApplyConfig(ctx context.Context, c model.Configuration, version uint64) error {
	g.configMu.Lock()
	defer g.configMu.Unlock()
	return g.applyAndSave(ctx, c, version, nil)
}

func (g *Gateway) applyAndSave(ctx context.Context, c model.Configuration, version uint64, update *pb.ConfigResp) error {
	if g.stopping.Load() {
		return context.Canceled
	}
	plans, err := g.prepareConnections(c, version, update)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	g.apply(c, version, plans)
	if err := configuration.Save(g.configDir, c, version); err != nil {
		slog.Error("保存网关配置失败", "error", err)
	}
	return nil
}

// ApplyUpdate validates the requested baseline again after acquiring the configuration lock.
func (g *Gateway) ApplyUpdate(ctx context.Context, expected uint64, update *pb.ConfigResp) error {
	g.configMu.Lock()
	defer g.configMu.Unlock()
	if g.stopping.Load() {
		return context.Canceled
	}
	if update == nil || update.BaseVersion != 0 && update.BaseVersion != expected {
		return errors.New("配置响应基础版本不匹配")
	}
	if expected != g.Version() {
		return errors.New("配置同步期间生效版本已变更")
	}
	c, err := configuration.Merge(g.configDir, g.id, update)
	if err != nil {
		return err
	}
	return g.applyAndSave(ctx, c, update.Version, update)
}
