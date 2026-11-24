package runtime

import (
	"context"
	"log/slog"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

func (g *Gateway) accept(ctx context.Context, batch []drivers.Result) {
	if ctx.Err() != nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	// 配置切换期间暂停接收实时结果，历史仍按采样时的选项处理。
	if !g.applying {
		g.samples.Add(g.version, batch)
	}
	// 实时上报按采集项合并，历史入库仍使用整批采样和采集时的存储选项。
	if !g.status.HistoryReady() {
		return
	}
	g.history.AddSamples(batch)
}

func (g *Gateway) reportCollection(ctx context.Context) {
	g.mu.Lock()
	// 在同一把锁下取批次、当前流和版本，防止切换时把批次标成别的版本。
	batch := g.samples.Take()
	st := g.sampleReports
	version := g.version
	g.mu.Unlock()
	// 取走即结束本周期。平台流未连接时这批实时值直接丢弃，历史走独立队列。
	if len(batch) == 0 || st == nil {
		return
	}
	// 发送在解锁后进行，等待平台接收期间采集回调仍能写入下一个周期的缓存。
	r := collection.Batch{Timestamp: model.Now(), Version: version, Samples: batch}
	// 当前流发送受阻时限时放弃该批次，让后续周期继续运行。
	select {
	case st <- r:
	case <-ctx.Done():
	case <-time.After(g.timeout):
	}
}

func (g *Gateway) updateInterval(milliseconds uint32) {
	if milliseconds == 0 {
		milliseconds = 1000
	}
	// 间隔相同时保持原执行时间，避免每次配置更新都重置上报节拍。
	if before := g.interval.Swap(milliseconds); before == milliseconds {
		return
	}
	interval := time.Duration(milliseconds) * time.Millisecond
	g.scheduler.Schedule(scheduler.Task{ID: "collection.report", Interval: interval, Run: g.reportCollection}, interval)
}

func (g *Gateway) SetSampleStream(ch chan collection.Batch) {
	g.mu.Lock()
	defer g.mu.Unlock()
	// 流切换时清掉上一条流积下的实时值，从新流开始重新收集。
	g.samples.Clear()
	g.sampleReports = ch
}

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
