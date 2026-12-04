package runtime

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/configuration"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/spool"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/status"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type Gateway struct {
	id, configDir      string
	deviceCtx          context.Context
	stopDevices        context.CancelFunc
	retries            sync.WaitGroup
	driverConstructors map[string]drivers.Constructor
	connections        map[string]*connection
	retry              time.Duration

	status   *status.Manager
	configMu sync.Mutex
	stopping atomic.Bool
	sampleReporter
}

type Options struct {
	ID            string
	ConfigDir     string
	BusinessDir   string
	Retry         time.Duration
	DebounceDelay time.Duration
}

func New(ctx context.Context, opts Options, tasks *scheduler.Scheduler, protocols map[string]drivers.Constructor) *Gateway {
	// 设备使用独立的取消信号，停机时可先停止采集，继续交付已生成的上报。
	deviceCtx, stopDevices := context.WithCancel(ctx)
	// 各模块在这里接线。调度器执行采集和周期任务，状态跟踪器、实时缓存和历史队列分别保管自己的数据。
	g := &Gateway{
		id:                 opts.ID,
		configDir:          opts.ConfigDir,
		retry:              opts.Retry,
		deviceCtx:          deviceCtx,
		stopDevices:        stopDevices,
		sampleReporter:     sampleReporter{scheduler: tasks},
		driverConstructors: protocols,
		connections:        map[string]*connection{},
	}
	g.status = status.NewManager(tasks, opts.DebounceDelay, g.reportState)
	g.Cache = spool.New(ctx, opts.BusinessDir, g.cacheWriteResult)
	return g
}

func (g *Gateway) Start() uint64 {
	cfg, version, readErr := configuration.Load(g.configDir, g.id)
	plans, err := g.prepareConnections(cfg, version, nil)
	// 本地配置校验失败时以空配置启动，等待平台重新下发。
	if err != nil {
		readErr = fmt.Errorf("%w: %v", configuration.ErrInvalid, err)
		cfg = configuration.Empty(g.id)
		version = 0
		plans = nil
	}
	// 配置生效会启动上报任务，先打开缓存以便保存首批离线数据。
	cacheErr := g.Cache.Open()
	g.apply(cfg, version, plans)
	if readErr != nil {
		slog.Error("读取本地配置失败", "error", readErr)
	}
	open := func(context.Context) {
		err := g.Cache.Open()
		g.CacheResult("open", err)
		if err == nil {
			g.scheduler.Remove("cache.open")
		}
	}
	if cacheErr != nil {
		g.CacheResult("open", cacheErr)
		g.scheduler.Schedule(scheduler.Task{ID: "cache.open", Interval: g.retry, Run: open}, g.retry)
	} else {
		g.CacheResult("open", nil)
	}
	g.retries.Go(func() { g.retryConnections(g.deviceCtx) })
	return version
}

// Drain 在平台流仍可用时停止设备和调度，交付最后一批采集与状态。
func (g *Gateway) Drain(ctx, network context.Context) error {
	g.stopping.Store(true)
	// 已进入的配置提交或重试必须先结束。
	g.configMu.Lock()
	g.configMu.Unlock()
	g.sampleReporter.mu.Lock()
	g.sampleReporter.closing = true
	g.sampleReporter.mu.Unlock()
	g.status.BeginDrain()
	g.Cache.BeginDrain()
	// 先停止派发，让在途读取沿用原连接收尾，再关闭设备上下文。
	g.scheduler.Shutdown(network)
	g.stopDevices()
	g.retries.Wait()
	for _, co := range g.connections {
		co.cancel()
		if co.driver != nil {
			co.driver.Close()
		}
	}
	clear(g.connections)
	g.reportPriority(network)
	g.finishSamples(network)
	g.status.Finish(network)
	return g.Cache.Close(ctx)
}

func (g *Gateway) Snapshot() model.Snapshot { return g.status.Snapshot() }

func (g *Gateway) ReportCurrentSnapshot() { g.status.ReportCurrent() }
