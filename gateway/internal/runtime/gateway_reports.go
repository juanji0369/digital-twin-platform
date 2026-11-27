package runtime

import (
	"context"
	"errors"
	"log/slog"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/spool"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type ReportSender interface {
	SendSamples(context.Context, *pb.CollectionReportReq) error
	SendPriority(context.Context, *pb.CollectionReportReq) error
	SendSnapshot(context.Context, *pb.StatusReportReq) error
}

func (g *Gateway) accept(ctx context.Context, batch []drivers.Result) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, r := range batch {
		if r.Priority {
			g.priority.Add(r)
		} else {
			g.samples.Add(r)
		}
	}
}
func (g *Gateway) cacheFailed(q spool.Queue, m proto.Message, err error) {
	if status.Code(err) == codes.InvalidArgument {
		slog.Error("丢弃格式错误的上报", "error", err)
		return
	}
	err = g.Cache.Add(q, m)
	kind := "普通采集批次"
	if q == spool.Snapshots {
		kind = "状态快照"
	}
	if errors.Is(err, spool.ErrNotOpen) {
		slog.Warn("补传缓存尚未打开，丢弃新条目", "type", kind, "count", 1)
		return
	}
	if errors.Is(err, spool.ErrCapacity) {
		slog.Warn("补传缓存已满，丢弃新条目", "type", kind, "count", 1)
		return
	}
	g.CacheResult("write."+kind, err)
}
func (g *Gateway) reportSamples(ctx context.Context) {
	g.mu.Lock()
	regular, downgraded := g.samples, g.downgraded
	g.samples, g.downgraded = make(collection.Buffer), nil
	g.mu.Unlock()
	for _, r := range append(downgraded, regular.Reports(model.Now())...) {
		if err := g.Reports.SendSamples(ctx, r); err != nil {
			g.cacheFailed(spool.Samples, r, err)
		}
	}
}
func (g *Gateway) reportPriority(ctx context.Context) {
	g.mu.Lock()
	priority := g.priority
	g.priority = make(collection.Buffer)
	g.mu.Unlock()
	for _, r := range priority.Reports(model.Now()) {
		if err := g.Reports.SendPriority(ctx, r); err != nil {
			if status.Code(err) == codes.InvalidArgument {
				slog.Error("丢弃格式错误的重点批次", "error", err)
				continue
			}
			g.mu.Lock()
			g.downgraded = append(g.downgraded, r)
			g.mu.Unlock()
		}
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
	g.scheduler.Schedule(scheduler.Task{ID: "collection.report", Interval: interval, Run: g.reportSamples}, interval)
	g.scheduler.Schedule(scheduler.Task{ID: "collection.priority", Interval: interval, Run: g.reportPriority}, interval)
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

func (g *Gateway) CacheResult(operation string, err error) {
	fallback := "COLLECTION_DB_WRITE_ERROR"
	if operation == "open" {
		fallback = "COLLECTION_DB_OPEN_ERROR"
	}
	if err != nil {
		slog.Error("补传缓存操作失败", "operation", operation, "error", err)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.status.SetCache(operation, spool.ErrorCode(err, fallback)) {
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
	// 窗口内每次变化都会更新快照，只有第一次安排定时任务。到期时取窗口内最新值。
	if g.debounce {
		return
	}
	g.debounce = true
	g.scheduler.Schedule(scheduler.Task{ID: "state.debounce", Run: func(context.Context) {
		g.mu.Lock()
		defer g.mu.Unlock()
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
	m := &pb.StatusReportReq{GatewayId: g.id, Timestamp: s.Timestamp, Version: s.Version, Status: wire.Runtime(s.Status)}
	if err := g.Reports.SendSnapshot(parent, m); err != nil {
		g.cacheFailed(spool.Snapshots, m, err)
	}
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

func (g *Gateway) ReportCurrentSnapshot(ctx context.Context) {
	g.mu.Lock()
	s := g.latestSnapshot
	if s.Timestamp == 0 {
		s = g.status.Snapshot(g.version)
	}
	g.mu.Unlock()
	g.reportState(ctx, s)
}
