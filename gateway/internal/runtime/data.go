package runtime

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"syscall"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
)

func (g *Gateway) accept(ctx context.Context, batch []drivers.Result) {
	if ctx.Err() != nil {
		return
	}
	g.latestMu.Lock()
	for _, r := range batch {
		key := r.Sample.Key()
		if old, exists := g.latest[key]; exists {
			if old.Timestamp > r.Sample.Timestamp {
				continue
			}
		} else if len(g.latest) >= g.latestCapacity {
			slog.Warn("周期上报缓存已满", "device", key.Device, "property", key.Property)
			continue
		}
		g.latest[key] = r.Sample
	}
	g.latestMu.Unlock()
	// 实时上报按采集项合并，历史入库仍使用整批采样和采集时的存储选项。
	for _, r := range batch {
		if r.Store {
			record := records.HistoryRecord{ID: model.ID(), Sample: r.Sample, Precision: r.Precision}
			select {
			case g.historyQueue <- record:
			case <-ctx.Done():
				return
			case <-g.deviceCtx.Done():
				return
			}
		}
	}
}

func (g *Gateway) reportCollection(ctx context.Context) {
	g.latestMu.Lock()
	// 交换缓存后再发送，设备接收协程可继续写入下一个周期。
	batch := g.latest
	g.latest = map[model.Key]model.Sample{}
	g.latestMu.Unlock()
	if len(batch) == 0 {
		return
	}
	client := g.currentStream()
	if client == nil {
		return
	}
	records := make([]*pb.Sample, 0, len(batch))
	for _, item := range batch {
		records = append(records, wire.Sample(item))
	}
	send, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	if err := client.Send(send, &pb.GatewayMessage{RequestId: model.ID(), Body: &pb.GatewayMessage_ReportReq{
		ReportReq: &pb.CollectionReq{GatewayId: g.id, BatchId: model.ID(), Timestamp: model.Now(), Records: records}}}); err != nil {
		slog.Warn("周期上报失败", "count", len(records), "error", err)
	}
}

func (g *Gateway) updateInterval(milliseconds uint32) {
	if milliseconds == 0 {
		milliseconds = 1000
	}
	if before := g.interval.Swap(milliseconds); before == milliseconds {
		return
	}
	interval := time.Duration(milliseconds) * time.Millisecond
	g.scheduler.Schedule(scheduler.Task{ID: "collection.report", Interval: interval, Run: g.reportCollection}, interval)
	select {
	case g.intervalChanged <- struct{}{}:
	default:
	}
}

func drain[T any](queue chan T) []T {
	rows := make([]T, len(queue))
	for i := range rows {
		rows[i] = <-queue
	}
	return rows
}

func diskFull(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, syscall.ENOSPC) ||
		strings.Contains(strings.ToLower(err.Error()), "no space left on device")
}

func (g *Gateway) writeWithSpaceRecovery(ctx context.Context, table records.Table, write func() error) error {
	for {
		err := write()
		if !diskFull(err) {
			return err
		}
		removed, cleanup := g.business.DiscardOldestDay(ctx, table)
		if cleanup != nil {
			return errors.Join(err, cleanup)
		}
		if !removed {
			return err
		}
	}
}

func (g *Gateway) writeBatch(ctx context.Context) {
	history := drain(g.historyQueue)
	states := drain(g.statusQueue)
	if len(history) > 0 {
		err := g.writeWithSpaceRecovery(ctx, records.History, func() error { return g.business.WriteHistory(ctx, history) })
		g.storageResult(false, "history.write", "HISTORY_WRITE_FAILED", err)
		if err != nil {
			slog.Error("采集历史批次丢弃", "count", len(history))
		}
	}
	if len(states) > 0 {
		err := g.writeWithSpaceRecovery(ctx, records.StatusHistory, func() error { return g.business.WriteStatus(ctx, states) })
		g.storageResult(false, "status.write", "EVENT_WRITE_FAILED", err)
		if err != nil {
			slog.Error("状态历史批次丢弃", "count", len(states))
		}
	}
}

func (g *Gateway) writer(ctx context.Context, wg *sync.WaitGroup) {
	defer wg.Done()
	interval := func() time.Duration { return time.Duration(max(g.interval.Load(), 1)) * time.Millisecond }
	timer := time.NewTimer(interval())
	defer timer.Stop()
	archive := time.NewTicker(g.archiveEvery)
	defer archive.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-g.intervalChanged:
			timer.Reset(interval())
		case <-timer.C:
			g.writeBatch(g.life)
			timer.Reset(interval())
		case <-archive.C:
			err := g.business.Maintain(ctx, uint64(time.Now().Add(-g.archiveAge).UnixMilli()))
			if ctx.Err() == nil {
				g.storageResult(false, "archive", "ARCHIVE_FAILED", err)
			}
		}
	}
}
