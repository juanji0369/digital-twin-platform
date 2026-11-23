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
