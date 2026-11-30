package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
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
	FinishSamples(context.Context, []*pb.CollectionReportReq) error
	SendPriority(context.Context, *pb.CollectionReportReq) error
	SendSnapshot(context.Context, *pb.StatusReportReq) error
}

func (g *Gateway) accept(ctx context.Context, batch []drivers.Result) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, r := range batch {
		// 停机只接收已派发轮询的结果，设备主动推送在此截断。
		if g.closing && r.Request == "" {
			continue
		}
		if r.Priority {
			g.priority.Add(r)
		} else {
			g.samples.Add(r)
		}
	}
	if g.priority.HasSamples() && !g.prioritySending && !g.closing {
		g.prioritySending = true
		g.scheduler.Schedule(scheduler.Task{ID: "collection.priority", Run: g.reportPriority}, 0)
	}
}

func (g *Gateway) cacheFailed(q spool.Queue, m proto.Message, err error) {
	if status.Code(err) == codes.InvalidArgument {
		slog.Error("丢弃格式错误的上报", "error", err)
		return
	}
	g.Cache.Enqueue(q, m)
}

func (g *Gateway) cacheWriteResult(q spool.Queue, count int, err error) {
	kind := "普通采集批次"
	if q == spool.Snapshots {
		kind = "状态快照"
	}
	if errors.Is(err, spool.ErrNotOpen) {
		slog.Warn("补传缓存尚未打开，丢弃新条目", "type", kind, "count", count)
		return
	}
	if errors.Is(err, spool.ErrCapacity) {
		slog.Warn("补传缓存已满，丢弃新条目", "type", kind, "count", count)
		return
	}
	if err != nil {
		slog.Error("补传批量写入失败，丢弃本批条目", "type", kind, "count", count, "error", err)
	}
	g.updateCacheStatus("write."+kind, err)
}
func (g *Gateway) takeSampleReports() []*pb.CollectionReportReq {
	g.mu.Lock()
	regular, downgraded := g.samples.Swap(), g.downgraded.Swap()
	g.mu.Unlock()
	// 批次独立持有样点，可以立即复用接收原始结果的切片。
	reports := collection.Reports(regular, model.Now())
	g.samples.Release()
	if len(downgraded) == 0 {
		return reports
	}
	return slices.Concat(downgraded, reports)
}

func (g *Gateway) reportSamples(ctx context.Context) {
	for _, r := range g.takeSampleReports() {
		if err := g.Reports.SendSamples(ctx, r); err != nil {
			g.cacheFailed(spool.Samples, r, err)
		}
	}
	g.downgraded.Release()
}

func (g *Gateway) finishSamples(ctx context.Context) error {
	tail := g.takeSampleReports()
	defer g.downgraded.Release()
	// 即使没有新尾批，也半关闭现有流，让 App 处理完此前的周期上报。
	err := g.Reports.FinishSamples(ctx, tail)
	if err == nil || len(tail) == 0 {
		return nil
	}
	if status.Code(err) == codes.InvalidArgument {
		points := 0
		for _, report := range tail {
			for _, d := range report.Devices {
				points += len(d.Samples)
			}
		}
		return fmt.Errorf("App 拒绝采集格式，丢弃全部未确认尾批，共 %d 批、%d 个样点: %w", len(tail), points, err)
	}
	for _, r := range tail {
		g.Cache.Enqueue(spool.Samples, r)
	}
	return nil
}

func (g *Gateway) reportPriority(ctx context.Context) {
	for {
		g.mu.Lock()
		if !g.priority.HasSamples() {
			g.prioritySending = false
			g.mu.Unlock()
			return
		}
		items := g.priority.Swap()
		g.mu.Unlock()
		for _, r := range collection.Reports(items, model.Now()) {
			if err := g.Reports.SendPriority(ctx, r); err != nil {
				if status.Code(err) == codes.InvalidArgument {
					slog.Error("丢弃格式错误的重点批次", "error", err)
					continue
				}
				g.mu.Lock()
				g.downgraded.Append(r)
				g.mu.Unlock()
			}
		}
		g.priority.Release()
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
	if err != nil {
		slog.Error("补传缓存操作失败", "operation", operation, "error", err)
	}
	g.updateCacheStatus(operation, err)
}
func (g *Gateway) updateCacheStatus(operation string, err error) {
	fallback := "COLLECTION_DB_WRITE_ERROR"
	if operation == "open" {
		fallback = "COLLECTION_DB_OPEN_ERROR"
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
	return g.snapshotLocked()
}

func (g *Gateway) snapshotLocked() model.Snapshot {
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
	if g.applying {
		return
	}
	g.latestSnapshot = g.status.Snapshot(g.version)
	// 窗口内每次变化都会更新快照，只有第一次安排定时任务。到期时取窗口内最新值。
	if g.closing || g.debounce {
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
	g.enqueueSnapshotLocked(snapshot)
}

func (g *Gateway) enqueueSnapshotLocked(snapshot model.Snapshot) {
	g.snapshots.Append(snapshot)
	// 始终只安排一个任务消费待发状态，避免多个任务竞争同一队列。
	if !g.sending && !g.closing {
		g.sending = true
		g.scheduler.Schedule(scheduler.Task{ID: "state.report", Run: g.sendStates}, 0)
	}
}

func (g *Gateway) sendStates(ctx context.Context) {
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
			g.reportState(ctx, s)
		}
		g.snapshots.Release()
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
	g.mu.Unlock()
	g.sendStates(ctx)
}

func (g *Gateway) ReportCurrentSnapshot() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closing {
		return
	}
	g.enqueueSnapshotLocked(g.snapshotLocked())
}
