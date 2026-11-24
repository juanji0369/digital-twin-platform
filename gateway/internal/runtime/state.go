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
	// 重建连接后，同标识旧驱动的迟到回调应被丢弃。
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
	// 只在汇总后的存储状态发生变化时生成状态更新。
	if g.status.SetStorage(config, operation, code) {
		g.changedLocked()
	}
}

func (g *Gateway) Snapshot() model.Snapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	// 配置应用期间对外返回上一份完整快照，响应仍使用当前时间戳。
	if g.applying {
		s := g.beforeApply
		s.Timestamp = model.Now()
		return s
	}
	return g.status.Snapshot(g.version)
}

func (g *Gateway) changedLocked() {
	// 先记录状态待处理。配置切换期间暂缓生成快照，停机时由收尾流程处理队列。
	g.dirty = true
	if g.closing || g.applying {
		return
	}
	g.latestSnapshot = g.status.Snapshot(g.version)
	// 历史逐次留存，上报才合并节流窗口内的多次变化。
	if g.status.HistoryReady() {
		g.history.AddSnapshot(g.id, g.latestSnapshot)
	}
	// 窗口内每次变化都会更新快照，只有第一次安排定时任务。到期时取窗口内最新值。
	if g.debounce {
		return
	}
	g.debounce = true
	g.debounceVersion++
	version := g.debounceVersion
	g.scheduler.Schedule(scheduler.Task{ID: "state.debounce", Run: func(context.Context) {
		g.mu.Lock()
		defer g.mu.Unlock()
		// 只允许属于当前节流窗口的任务将快照入队。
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
	// 快照队列满时丢弃最旧项，为更新的状态留出空间。
	if len(g.pending) == g.stateCapacity {
		slog.Warn("网关状态队列已满", "discardedAt", g.pending[0].Timestamp)
		copy(g.pending, g.pending[1:])
		g.pending = g.pending[:len(g.pending)-1]
	}
	g.pending = append(g.pending, snapshot)
	// 始终只安排一个任务消费待发状态，避免多个任务竞争同一队列。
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
		// 先从队头取走快照并释放锁，再交给上报逻辑。清空旧槽位可释放其中持有的引用。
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
	// 先尝试非阻塞投递。状态锁把流替换和发送串起来，发送期间使用的是同一个通道。
	select {
	case ch <- s:
		return
	default:
	}
	// 平台流缓冲满时淘汰最旧待发项，保留当前快照。
	select {
	case <-ch:
	default:
	}
	ch <- s
}

func (g *Gateway) finishStates(ctx context.Context) {
	g.mu.Lock()
	// 停机可能发生在节流窗口内，先把尚未入队的最新状态补上。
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
	// 日志读写共用状态更新入口，跟踪器按操作保存故障并计算对外状态。
	if g.status.SetLog(read, code) {
		g.changedLocked()
	}
}

func (g *Gateway) SetStatusStream(ch chan model.Snapshot) model.Snapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	// 绑定状态流和取初始快照共用状态锁，后续变化才能投递到新流。
	g.statusReports = ch
	if g.latestSnapshot.Timestamp != 0 {
		return g.latestSnapshot
	}
	return g.status.Snapshot(g.version)
}
