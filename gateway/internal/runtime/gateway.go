package runtime

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/configuration"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/history"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/status"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

type Gateway struct {
	sampleReports                 chan collection.Batch
	statusReports                 chan model.Snapshot
	id                            string
	configDir                     string
	business                      atomic.Pointer[records.Store]
	deviceCtx                     context.Context
	stopDevices                   context.CancelFunc
	retries                       sync.WaitGroup
	scheduler                     *scheduler.Scheduler
	drivers                       map[string]drivers.Constructor
	connections                   map[string]*connection
	timeout, retry, debounceDelay time.Duration
	stateCapacity                 int

	status                                      *status.Tracker
	configMu                                    sync.Mutex
	mu                                          sync.Mutex
	config                                      model.Configuration
	version                                     uint64
	active                                      map[string]*connection
	beforeApply                                 model.Snapshot
	applying, closing, debounce, dirty, sending bool
	debounceVersion                             uint64
	latestSnapshot                              model.Snapshot
	pending                                     []model.Snapshot

	samples  collection.Buffer
	interval atomic.Uint32
	history  *history.Buffer
}

type Options struct {
	ID                    string
	ConfigDir             string
	Timeout               time.Duration
	Retry                 time.Duration
	DebounceDelay         time.Duration
	StateCapacity         int
	SampleCapacity        int
	HistoryCapacity       int
	StatusHistoryCapacity int
}

func New(ctx context.Context, opts Options, tasks *scheduler.Scheduler, protocols map[string]drivers.Constructor) *Gateway {
	// 设备使用独立的取消信号，停机时可先停止采集，继续交付已生成的上报。
	deviceCtx, stopDevices := context.WithCancel(ctx)
	// 各模块在这里接线。调度器执行采集和周期任务，状态跟踪器、实时缓存和历史队列分别保管自己的数据。
	return &Gateway{
		id:            opts.ID,
		configDir:     opts.ConfigDir,
		timeout:       opts.Timeout,
		retry:         opts.Retry,
		debounceDelay: opts.DebounceDelay,
		stateCapacity: opts.StateCapacity,
		deviceCtx:     deviceCtx,
		stopDevices:   stopDevices,
		scheduler:     tasks,
		drivers:       protocols,
		connections:   map[string]*connection{},
		active:        map[string]*connection{},
		status:        status.NewTracker(),
		samples:       collection.NewBuffer(opts.SampleCapacity),
		history:       history.NewBuffer(opts.HistoryCapacity, opts.StatusHistoryCapacity),
	}
}

func (g *Gateway) Start(openHistory func() (*records.Store, error), archiveEvery, archiveAge time.Duration) uint64 {
	cfg, version, readErr := configuration.Load(g.configDir, g.id)
	plans, err := configuration.Prepare(cfg)
	// 本地配置校验失败时以空配置启动，等待平台重新下发。
	if err != nil {
		readErr = fmt.Errorf("%w: %v", configuration.ErrInvalid, err)
		cfg = configuration.Empty(g.id)
		version = 0
		plans = nil
	}
	// 恢复配置后再打开历史库并启动连接重试。文件读取结果单独反映在配置存储状态上。
	g.apply(cfg, version, plans)
	g.storageResult(true, "config", configuration.ErrorCode(readErr, "FILE_READ_ERROR"), readErr)
	g.startHistory(openHistory, archiveEvery, archiveAge)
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
	g.reportCollection(ctx)
	g.finishStates(ctx)
}

// Close 在平台查询和配置同步退出后释放连接与历史库。
func (g *Gateway) Close(ctx context.Context) {
	// 关闭每个驱动并等待其后台读取结束，再集中处理历史队列。
	for _, co := range g.connections {
		co.cancel()
		if co.driver != nil {
			co.driver.Close()
		}
	}
	// Drain 已等待调度任务退出，此处继续写入剩余批次，直到无进展或超时。
	for ctx.Err() == nil && g.writeBatch(ctx) {
	}
	if store := g.business.Load(); store != nil {
		store.Close()
	}
}

func (g *Gateway) HistoryStore() *records.Store { return g.business.Load() }

func (g *Gateway) startHistory(open func() (*records.Store, error), archiveEvery, archiveAge time.Duration) {
	// 打开成功后通过原子指针把历史库发布给调度任务和平台查询流，启动和重试共用同一逻辑。
	openStore := func(context.Context) {
		store, err := open()
		if err == nil {
			g.business.Store(store)
			g.scheduler.Remove("history.open")
		}
		g.storageResult(false, "open", history.ErrorCode(err, "COLLECTION_DB_OPEN_ERROR"), err)
	}
	openStore(g.deviceCtx)
	// 打开失败时安排重试，其他运行任务仍可继续。
	if g.business.Load() == nil {
		g.scheduler.Schedule(scheduler.Task{ID: "history.open", Interval: g.retry, Run: openStore}, g.retry)
	}
	// 正常运行时每秒尝试写入待处理历史。归档使用另一个任务，周期独立配置。
	g.scheduler.Schedule(scheduler.Task{ID: "history.write", Interval: time.Second, Run: func(ctx context.Context) {
		g.writeBatch(ctx)
	}}, time.Second)
	g.scheduler.Schedule(scheduler.Task{ID: "history.archive", Interval: archiveEvery, Run: func(ctx context.Context) {
		if store := g.business.Load(); store != nil {
			// 将早于归档时间阈值的记录交给历史库维护，并由库应用保留策略。
			err := store.Maintain(ctx, uint64(time.Now().Add(-archiveAge).UnixMilli()))
			if ctx.Err() == nil {
				g.storageResult(false, "archive", history.ErrorCode(err, "COLLECTION_DB_WRITE_ERROR"), err)
			}
		}
	}}, archiveEvery)
}

func (g *Gateway) writeBatch(ctx context.Context) bool {
	// 传入当前历史库和状态回调，让采集历史、状态历史的写入故障分别登记。
	return g.history.Flush(ctx, g.business.Load(), func(operation, code string, err error) { g.storageResult(false, operation, code, err) })
}
