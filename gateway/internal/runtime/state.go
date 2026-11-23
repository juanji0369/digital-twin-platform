package runtime

import (
	"context"
	"log/slog"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

func (g *Gateway) setConnection(id string, co *connection, device, code string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.active[id] != co || co.ctx.Err() != nil {
		return
	}
	if g.status.SetConnection(id, device, code) {
		g.changedLocked()
	}
}

func (g *Gateway) storageResult(config bool, operation, code string, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err != nil {
		slog.Error("网关存储操作失败", "operation", operation, "error", err)
	} else {
		code = ""
	}
	if g.status.SetStorage(config, operation, code) {
		g.changedLocked()
	}
}

func (g *Gateway) Snapshot() model.Snapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.applying {
		s := g.beforeApply
		s.Timestamp = model.Now()
		return s
	}
	return g.status.Snapshot(g.version)
}

func (g *Gateway) changedLocked() {
	g.dirty = true
	if g.closing || g.applying {
		return
	}
	g.latestSnapshot = g.status.Snapshot(g.version)
	if g.status.HistoryReady() {
		g.history.AddSnapshot(g.id, g.latestSnapshot)
	}
	if g.debounce {
		return
	}
	g.debounce = true
	g.debounceVersion++
	version := g.debounceVersion
	g.scheduler.Schedule(scheduler.Task{ID: "state.debounce", Run: func(context.Context) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if !g.debounce || version != g.debounceVersion {
			return
		}
		g.debounce = false
		if g.applying {
			return
		}
		g.takeSnapshotLocked()
	}}, g.debounceDelay)
}

func (g *Gateway) takeSnapshotLocked() {
	g.dirty = false
	snapshot := g.latestSnapshot
	if snapshot.Timestamp == 0 {
		snapshot = g.status.Snapshot(g.version)
	}
	if len(g.pending) == g.stateCapacity {
		slog.Warn("网关状态队列已满", "discardedAt", g.pending[0].Timestamp)
		copy(g.pending, g.pending[1:])
		g.pending = g.pending[:len(g.pending)-1]
	}
	g.pending = append(g.pending, snapshot)
	if !g.sending && !g.closing {
		g.sending = true
		g.scheduler.Schedule(scheduler.Task{ID: "state.report", Run: g.sendStates}, 0)
	}
}

func (g *Gateway) sendStates(ctx context.Context) {
	for {
		g.mu.Lock()
		if ctx.Err() != nil || len(g.pending) == 0 || g.closing {
			g.sending = false
			g.mu.Unlock()
			return
		}
		s := g.pending[0]
		g.pending[0] = model.Snapshot{}
		g.pending = g.pending[1:]
		g.mu.Unlock()
		g.reportState(ctx, s)
	}
}

func (g *Gateway) reportState(parent context.Context, s model.Snapshot) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ch := g.statusReports
	if ch == nil || parent.Err() != nil {
		return
	}
	select {
	case ch <- s:
		return
	default:
	}
	select {
	case <-ch:
	default:
	}
	ch <- s
}

func (g *Gateway) finishStates(ctx context.Context) {
	g.mu.Lock()
	if g.dirty {
		g.takeSnapshotLocked()
	}
	items := g.pending
	g.pending = nil
	g.mu.Unlock()
	for _, s := range items {
		g.reportState(ctx, s)
	}
}

func (g *Gateway) LogReadResult(code string) { g.setLogState(true, code) }

func (g *Gateway) LogWriteResult(code string) { g.setLogState(false, code) }

func (g *Gateway) setLogState(read bool, code string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.status.SetLog(read, code) {
		g.changedLocked()
	}
}

func (g *Gateway) SetStatusStream(ch chan model.Snapshot) model.Snapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.statusReports = ch
	if g.latestSnapshot.Timestamp != 0 {
		return g.latestSnapshot
	}
	return g.status.Snapshot(g.version)
}
