package runtime

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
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
