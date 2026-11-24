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
