package runtime

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/configuration"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/spool"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/status"
	"github.com/yuzhiyi520/digital-twin-platform/internal/batch"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type Gateway struct {
	Reports              ReportSender
	Cache                *spool.Store
	id, configDir        string
	deviceCtx            context.Context
	stopDevices          context.CancelFunc
	retries              sync.WaitGroup
	scheduler            *scheduler.Scheduler
	drivers              map[string]drivers.Constructor
	connections          map[string]*connection
	retry, debounceDelay time.Duration

	status                                      *status.Tracker
	configMu                                    sync.Mutex
	mu                                          sync.Mutex
	config                                      model.Configuration
	version                                     uint64
	active                                      map[string]*connection
	beforeApply                                 model.Snapshot
	applying, closing, debounce, dirty, sending bool
	latestSnapshot                              model.Snapshot
	snapshots                                   batch.Buffer[model.Snapshot]

	samples         collection.Buffer
	interval        atomic.Uint32
	priority        collection.Buffer
	prioritySending bool
	downgraded      batch.Buffer[*pb.CollectionReportReq]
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
		id:            opts.ID,
		configDir:     opts.ConfigDir,
		retry:         opts.Retry,
		debounceDelay: opts.DebounceDelay,
		deviceCtx:     deviceCtx,
		stopDevices:   stopDevices,
		scheduler:     tasks,
		drivers:       protocols,
		connections:   map[string]*connection{},
		active:        map[string]*connection{},
		status:        status.NewTracker(),
	}
	g.Cache = spool.New(ctx, opts.BusinessDir, g.cacheWriteResult)
	return g
}

func (g *Gateway) Start() uint64 {
	cfg, version, readErr := configuration.Load(g.configDir, g.id)
	plans, err := configuration.Prepare(cfg)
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
func (g *Gateway) Drain(ctx context.Context) {
	g.mu.Lock()
	g.closing = true
	g.mu.Unlock()
	// 设备先停止产生新结果，再等待调度任务退出，最后交付剩余上报。
	g.stopDevices()
	g.retries.Wait()
	g.scheduler.Shutdown(ctx)
	if ctx.Err() != nil {
		return
	}
	g.reportPriority(ctx)
	// 最后一轮重点上报失败时，也交付降级后的普通批次。
	g.reportSamples(ctx)
	g.finishStates(ctx)
}

// Close 在平台查询和配置同步退出后释放设备连接与补传缓存。
func (g *Gateway) Close(ctx context.Context) {
	// 驱动收尾和缓存排空可以同时进行，慢设备不会占用 SQLite 的剩余写入时间。
	driversDone := make(chan struct{})
	go func() {
		defer close(driversDone)
		for _, co := range g.connections {
			co.cancel()
			if co.driver != nil {
				co.driver.Close()
			}
		}
	}()
	g.Cache.Close(ctx)
	select {
	case <-driversDone:
	case <-ctx.Done():
	}
}
