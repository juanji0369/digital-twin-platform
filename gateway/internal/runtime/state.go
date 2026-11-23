package runtime

import (
	"context"
	"log/slog"
	"sort"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

func (g *Gateway) setConnection(id string, co *connection, device, code string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.active[id] != co || co.ctx.Err() != nil {
		return
	}
	old, exists := g.issues[id]
	if code == "OK" {
		if !exists {
			return
		}
		delete(g.issues, id)
	} else {
		if exists && old.Status == code {
			return
		}
		g.issues[id] = model.Issue{DeviceID: device, CommunicationID: id, State: model.State{Status: code, Timestamp: model.Now()}}
	}
	g.changedLocked()
}

func (g *Gateway) storageResult(config bool, operation, code string, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	faults, state := g.collectionFaults, &g.storage.Collection
	if config {
		faults, state = g.configFaults, &g.storage.Config
	}
	if err != nil {
		faults[operation] = code
		slog.Error("网关存储操作失败", "operation", operation, "error", err)
	} else {
		delete(faults, operation)
	}
	if len(faults) > 0 {
		if faults[operation] == "" {
			for _, existing := range faults {
				if existing == state.Status {
					return
				}
			}
			keys := make([]string, 0, len(faults))
			for key := range faults {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			code = faults[keys[0]]
		}
	} else if len(faults) == 0 {
		code = "OK"
	}
	if state.Status != code {
		*state = model.State{Status: code, Timestamp: model.Now()}
		g.changedLocked()
	}
}

func (g *Gateway) snapshot() model.Snapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.applying {
		s := g.beforeApply
		s.Timestamp = model.Now()
		return s
	}
	return g.snapshotLocked()
}

func (g *Gateway) snapshotLocked() model.Snapshot {
	s := model.Snapshot{Timestamp: model.Now(), Version: g.version, Status: model.Runtime{
		DeviceTotal: g.deviceTotal, ConnectionTotal: g.connectionTotal, PropertyTotal: g.propertyTotal,
		ConnectionIssues: make([]model.Issue, 0, len(g.issues)), Storage: g.storage}}
	for _, issue := range g.issues {
		s.Status.ConnectionIssues = append(s.Status.ConnectionIssues, issue)
	}
	sort.Slice(s.Status.ConnectionIssues, func(i, j int) bool {
		return s.Status.ConnectionIssues[i].CommunicationID < s.Status.ConnectionIssues[j].CommunicationID
	})
	return s
}

func (g *Gateway) changedLocked() {
	g.dirty = true
	if g.closing || g.applying {
		return
	}
	g.latestSnapshot = g.snapshotLocked()
	if g.storage.Collection.Status == "OK" && len(g.statusQueue) < cap(g.statusQueue) {
		r := records.SnapshotRecord(g.id, g.latestSnapshot)
		r.ID = model.ID()
		g.statusQueue = append(g.statusQueue, r)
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

func (g *Gateway) streamReady() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.applying {
		g.streamSnapshot = true
		return
	}
	g.debounce = false
	g.scheduler.Remove("state.debounce")
	g.takeSnapshotLocked()
}

func (g *Gateway) takeSnapshotLocked() {
	g.dirty = false
	g.streamSnapshot = false
	snapshot := g.latestSnapshot
	if snapshot.Timestamp == 0 {
		snapshot = g.snapshotLocked()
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
