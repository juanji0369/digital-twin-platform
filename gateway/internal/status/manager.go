package status

import (
	"context"
	"sync"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/batch"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

// Manager publishes complete snapshots across configuration changes and drains them in order.
type Manager struct {
	mu      sync.Mutex
	tracker *Tracker
	version uint64

	applying    bool
	beforeApply model.Snapshot

	latestSnapshot model.Snapshot
	dirty          bool // 最近一次变化尚未入队
	debounce       bool // 节流窗口已开启
	debounceDelay  time.Duration

	snapshots batch.Buffer[model.Snapshot]
	sending   bool
	closing   bool
	scheduler *scheduler.Scheduler
	send      func(context.Context, model.Snapshot)
}

func NewManager(s *scheduler.Scheduler, delay time.Duration, send func(context.Context, model.Snapshot)) *Manager {
	return &Manager{tracker: NewTracker(), scheduler: s, debounceDelay: delay, send: send}
}

func (g *Manager) Version() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.version
}

func (g *Manager) BeginApply() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.beforeApply = g.tracker.Snapshot(g.version)
	g.applying = true
}

func (g *Manager) Commit(version uint64, devices, connections, properties uint32) {
	g.mu.Lock()
	defer g.mu.Unlock()
	changed := g.tracker.SetTotals(devices, connections, properties)
	previous := g.version
	g.version = version
	g.beforeApply = model.Snapshot{}
	g.applying = false
	if changed || previous != version || g.dirty {
		g.changedLocked()
	}
}

func (g *Manager) Connection(ctx context.Context, id, device, code string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if ctx.Err() == nil && g.tracker.SetConnection(id, device, code) {
		g.changedLocked()
	}
}

func (g *Manager) RemoveConnection(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tracker.RemoveConnection(id)
}

func (g *Manager) Cache(operation, code string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.tracker.SetCache(operation, code) {
		g.changedLocked()
	}
}

func (g *Manager) BeginDrain() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closing = true
}

func (g *Manager) Snapshot() model.Snapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.snapshotLocked()
}

func (g *Manager) snapshotLocked() model.Snapshot {
	// 配置应用期间对外返回上一份完整快照，响应仍使用当前时间戳。
	if g.applying {
		s := g.beforeApply
		s.Timestamp = model.Now()
		return s
	}
	return g.tracker.Snapshot(g.version)
}

func (g *Manager) changedLocked() {
	// 先记录状态待处理。配置切换期间暂缓生成快照，停机时由收尾流程处理队列。
	g.dirty = true
	if g.applying {
		return
	}
	g.latestSnapshot = g.tracker.Snapshot(g.version)
	// 窗口内每次变化都会更新快照，只有第一次安排定时任务。到期时取窗口内最新值。
	if g.closing || g.debounce {
		return
	}
	g.debounce = true
	g.takeSnapshotLocked()
	g.scheduleWindowLocked()
}

func (g *Manager) scheduleWindowLocked() {
	g.scheduler.Schedule(scheduler.Task{ID: "state.debounce", Run: func(context.Context) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if !g.dirty || g.applying || g.closing {
			g.debounce = false
			return
		}
		g.takeSnapshotLocked()
		g.scheduleWindowLocked()
	}}, g.debounceDelay)
}

func (g *Manager) takeSnapshotLocked() {
	g.dirty = false
	snapshot := g.latestSnapshot
	if snapshot.Timestamp == 0 {
		snapshot = g.tracker.Snapshot(g.version)
	}
	g.enqueueSnapshotLocked(snapshot)
}

func (g *Manager) enqueueSnapshotLocked(snapshot model.Snapshot) {
	g.snapshots.Append(snapshot)
	// 始终只安排一个任务消费待发状态，避免多个任务竞争同一队列。
	if !g.sending && !g.closing {
		g.sending = true
		g.scheduler.Schedule(scheduler.Task{ID: "state.report", Run: g.sendStates}, 0)
	}
}

func (g *Manager) sendStates(ctx context.Context) {
	for {
		g.mu.Lock()
		if len(g.snapshots.Pending()) == 0 {
			g.sending = false
			g.mu.Unlock()
			return
		}
		items := g.snapshots.Swap()
		g.mu.Unlock()
		for _, s := range items {
			g.send(ctx, s)
		}
		g.snapshots.Release()
	}
}

func (g *Manager) Finish(ctx context.Context) {
	g.mu.Lock()
	// 停机可能发生在节流窗口内，先把尚未入队的最新状态补上。
	if g.dirty {
		g.takeSnapshotLocked()
	}
	g.mu.Unlock()
	g.sendStates(ctx)
}

func (g *Manager) ReportCurrent() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closing {
		return
	}
	g.enqueueSnapshotLocked(g.snapshotLocked())
}
