package runtime

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"syscall"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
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
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.storage.Collection.Status != "OK" {
		return
	}
	for _, r := range batch {
		if r.Store && len(g.historyQueue) < cap(g.historyQueue) {
			g.historyQueue = append(g.historyQueue, records.HistoryRecord{ID: model.ID(), Sample: r.Sample, Precision: r.Precision})
		}
	}

}

func (g *Gateway) reportCollection(ctx context.Context) {
	g.mu.Lock()
	g.latestMu.Lock()
	batch := g.latest
	g.latest = map[model.Key]model.Sample{}
	st := g.sampleReports
	version := g.version
	g.latestMu.Unlock()
	g.mu.Unlock()
	if len(batch) == 0 || st == nil {
		return
	}
	r := &pb.CollectionReportReq{Timestamp: model.Now(), Version: version}
	for _, s := range batch {
		p := &pb.ReportSample{DeviceId: s.DeviceID, PropertyId: s.PropertyID}
		switch {
		case s.Code != "":
			p.Result = &pb.ReportSample_Code{Code: s.Code}
		case s.TransformType == "float64":
			p.Result = &pb.ReportSample_ValueFloat64{ValueFloat64: *s.Value}
		default:
			p.Result = &pb.ReportSample_Value{Value: float32(*s.Value)}
		}
		r.Samples = append(r.Samples, p)
	}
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
	if before := g.interval.Swap(milliseconds); before == milliseconds {
		return
	}
	interval := time.Duration(milliseconds) * time.Millisecond
	g.scheduler.Schedule(scheduler.Task{ID: "collection.report", Interval: interval, Run: g.reportCollection}, interval)
}

func diskFull(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, syscall.ENOSPC) ||
		strings.Contains(strings.ToLower(err.Error()), "no space left on device")
}

func (g *Gateway) writeWithSpaceRecovery(ctx context.Context, table records.Table, write func() error) error {
	err := write()
	if !diskFull(err) {
		return err
	}
	removed, cleanup := g.business.Load().DiscardOldestDay(ctx, table)
	if cleanup != nil {
		return errors.Join(err, cleanup)
	}
	if !removed {
		return err
	}
	return write()
}

func databaseError(err error, fallback string) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	switch {
	case diskFull(err):
		return "COLLECTION_DB_DISK_FULL"
	case errors.Is(err, syscall.EROFS) || strings.Contains(msg, "read-only"):
		return "COLLECTION_DB_READ_ONLY"
	case errors.Is(err, syscall.EACCES) || strings.Contains(msg, "permission denied"):
		return "COLLECTION_DB_PERMISSION_DENIED"
	case strings.Contains(msg, "conflicting lock") || strings.Contains(msg, "could not set lock"):
		return "COLLECTION_DB_LOCKED"
	case strings.Contains(msg, "not a valid duckdb") || strings.Contains(msg, "corrupt"):
		return "COLLECTION_DB_CORRUPTED"
	case strings.Contains(msg, "incompatible") || strings.Contains(msg, "unsupported storage version"):
		return "COLLECTION_DB_INCOMPATIBLE"
	default:
		return fallback
	}
}

func (g *Gateway) writeBatch(ctx context.Context) {
	store := g.business.Load()
	if store == nil {
		return
	}
	// 写入期间允许在队尾添加记录。提交成功后才释放对应的队首。
	g.mu.Lock()
	history := slices.Clone(g.historyQueue)
	states := slices.Clone(g.statusQueue)
	g.mu.Unlock()
	if len(history) > 0 {
		err := g.writeWithSpaceRecovery(ctx, records.History, func() error { return store.WriteHistory(ctx, history) })
		if err == nil {
			g.mu.Lock()
			g.historyQueue = slices.Delete(g.historyQueue, 0, len(history))
			g.mu.Unlock()
		}
		g.storageResult(false, "history.write", databaseError(err, "COLLECTION_DB_WRITE_ERROR"), err)
	}
	if len(states) > 0 {
		err := g.writeWithSpaceRecovery(ctx, records.StatusHistory, func() error { return store.WriteStatus(ctx, states) })
		if err == nil {
			g.mu.Lock()
			g.statusQueue = slices.Delete(g.statusQueue, 0, len(states))
			g.mu.Unlock()
		}
		g.storageResult(false, "status.write", databaseError(err, "COLLECTION_DB_WRITE_ERROR"), err)
	}
}
