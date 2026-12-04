package runtime

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/spool"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type sampleReporter struct {
	Reports         ReportSender
	Cache           *spool.Store
	scheduler       *scheduler.Scheduler
	mu              sync.Mutex
	closing         bool
	samples         collection.Buffer
	interval        atomic.Uint32
	priority        collection.Buffer
	prioritySending bool
}

func (g *sampleReporter) accept(ctx context.Context, batch []collection.Result) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, r := range batch {
		// 停机只接收已派发轮询的结果，设备主动推送在此截断。
		if g.closing && r.RequestID == "" {
			continue
		}
		if r.PriorityReport {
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

func (g *sampleReporter) takeSampleReports() []*pb.CollectionReportReq {
	g.mu.Lock()
	regular := g.samples.Swap()
	g.mu.Unlock()
	var reports []*pb.CollectionReportReq
	for report := range collection.Reports(regular, model.Now()) {
		reports = append(reports, report)
	}
	g.samples.Release()
	return reports
}

func (g *sampleReporter) reportSamples(ctx context.Context) {
	for _, r := range g.takeSampleReports() {
		if err := g.Reports.SendSamples(ctx, r); err != nil {
			g.Cache.Enqueue(spool.Samples, r)
		}
	}
}

func (g *sampleReporter) finishSamples(ctx context.Context) {
	tail := g.takeSampleReports()
	if len(tail) == 0 {
		return
	}
	if err := g.Reports.FinishSamples(ctx, tail); err != nil {
		// 最终响应失败时无法区分哪些尾批已送达，整组保留供下次补传。
		for _, r := range tail {
			g.Cache.Enqueue(spool.Samples, r)
		}
	}
}

func (g *sampleReporter) reportPriority(ctx context.Context) {
	for {
		g.mu.Lock()
		if !g.priority.HasSamples() {
			g.prioritySending = false
			g.mu.Unlock()
			return
		}
		items := g.priority.Swap()
		g.mu.Unlock()
		for r, results := range collection.Reports(items, model.Now()) {
			if err := g.Reports.SendPriority(ctx, r); err != nil {
				if status.Code(err) == codes.InvalidArgument {
					slog.Error("丢弃格式错误的重点批次", "error", err)
					continue
				}
				g.mu.Lock()
				for _, result := range results {
					g.samples.Add(result)
				}
				g.mu.Unlock()
			}
		}
		g.priority.Release()
	}
}

func (g *sampleReporter) updateInterval(milliseconds uint32) {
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
