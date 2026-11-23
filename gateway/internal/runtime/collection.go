package runtime

import (
	"context"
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
	batch := g.samples.Take()
	st := g.sampleReports
	version := g.version
	g.mu.Unlock()
	if len(batch) == 0 || st == nil {
		return
	}
	r := collection.Batch{Timestamp: model.Now(), Version: version, Samples: batch}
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

func (g *Gateway) SetSampleStream(ch chan collection.Batch) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.samples.Clear()
	g.sampleReports = ch
}
