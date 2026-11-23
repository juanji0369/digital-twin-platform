package runtime

import (
	"context"

	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
	"github.com/yuzhiyi520/digital-twin-platform/internal/settings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
)

type Gateway struct {
	logDir                                                  string
	sampleReports                                           chan *pb.CollectionReportReq
	statusReports                                           chan model.Snapshot
	id                                                      string
	configDir                                               string
	business                                                atomic.Pointer[records.Store]
	life, deviceCtx                                         context.Context
	scheduler                                               *scheduler.Scheduler
	drivers                                                 map[string]drivers.Constructor
	connections                                             map[string]*connection
	timeout, retry, debounceDelay, archiveEvery, archiveAge time.Duration
	stateCapacity, latestCapacity                           int
	queryWG                                                 sync.WaitGroup

	configMu                                                    sync.Mutex
	mu                                                          sync.Mutex
	stream                                                      *stream
	request                                                     *syncRequest
	syncVersion                                                 uint64
	config                                                      model.Configuration
	version                                                     uint64
	deviceTotal, connectionTotal, propertyTotal                 uint32
	active                                                      map[string]*connection
	issues                                                      map[string]model.Issue
	storage                                                     model.Storage
	configFaults, collectionFaults                              map[string]string
	beforeApply                                                 model.Snapshot
	applying, closing, debounce, dirty, sending, streamSnapshot bool
	debounceVersion                                             uint64
	latestSnapshot                                              model.Snapshot
	pending                                                     []model.Snapshot

	latestMu     sync.Mutex
	latest       map[model.Key]model.Sample
	interval     atomic.Uint32
	historyQueue []records.HistoryRecord
	statusQueue  []records.StatusRecord
}

type config struct {
	id, token, platform, statusAddr, configDir, businessPath                string
	concurrency, historyQueue, statusQueue, stateQueue, latest              uint64
	historyDays, stateDays, historyLimit, stateLimit                        uint64
	timeout, retry, keepalive, shutdown, debounce, archiveEvery, archiveAge time.Duration
}

func readSettings() (config, error) {
	c := config{id: os.Getenv("GATEWAY_ID"), token: os.Getenv("GATEWAY_TOKEN"), platform: os.Getenv("APP_GRPC_ADDR"),
		statusAddr: settings.Env("GATEWAY_STATUS_ADDR", "127.0.0.1:9080"), configDir: settings.Env("GATEWAY_CONFIG_DIR", "./data/gateway/config"),
		businessPath: settings.Env("BUSINESS_DATA_PATH", "./data/gateway/business")}
	if c.id == "" || c.token == "" || c.platform == "" {
		return c, fmt.Errorf("需要 GATEWAY_ID、GATEWAY_TOKEN 和 APP_GRPC_ADDR")
	}
	numbers := []struct {
		key           string
		dest          *uint64
		fallback, max uint64
	}{
		{"TASK_CONCURRENCY", &c.concurrency, 10, 1024},
		{"HISTORY_QUEUE_CAPACITY", &c.historyQueue, 4096, 1000000},
		{"STATUS_HISTORY_QUEUE_CAPACITY", &c.statusQueue, 128, 1000000},
		{"STATE_QUEUE_CAPACITY", &c.stateQueue, 32, 1000000},
		{"COLLECTION_CAPACITY", &c.latest, 4096, 1000000},
		{"HISTORY_RETENTION_DAYS", &c.historyDays, 7, 36500},
		{"STATUS_RETENTION_DAYS", &c.stateDays, 7, 36500},
		{"HISTORY_RECORD_LIMIT", &c.historyLimit, 10000000, 4294967295},
		{"STATUS_RECORD_LIMIT", &c.stateLimit, 1000000, 4294967295},
	}
	for _, n := range numbers {
		v, err := settings.Number(n.key, n.fallback)
		if err != nil || v > n.max {
			return c, fmt.Errorf("%s 超出允许范围", n.key)
		}
		*n.dest = v
	}
	times := []struct {
		key      string
		dest     *time.Duration
		fallback uint64
	}{
		{"GATEWAY_REQUEST_TIMEOUT_MS", &c.timeout, 3000},
		{"GATEWAY_RETRY_MS", &c.retry, 1000},
		{"GATEWAY_KEEPALIVE_MS", &c.keepalive, 30000},
		{"GATEWAY_SHUTDOWN_MS", &c.shutdown, 10000},
		{"GATEWAY_STATE_DEBOUNCE_MS", &c.debounce, 500},
		{"GATEWAY_ARCHIVE_INTERVAL_MS", &c.archiveEvery, 60000},
		{"GATEWAY_ARCHIVE_AGE_MS", &c.archiveAge, 3600000},
	}
	for _, t := range times {
		v, err := settings.Millis(t.key, t.fallback)
		if err != nil {
			return c, err
		}
		*t.dest = v
	}
	return c, nil
}

func Run(ctx context.Context) error {
	c, err := readSettings()
	if err != nil {
		return err
	}
	cfg, version, readErr := loadConfig(c.configDir, c.id)
	plans, err := prepare(cfg)
	if err != nil {
		readErr = fmt.Errorf("%w: %v", errConfigInvalid, err)
		cfg = emptyConfig(c.id)
		version = 0
		plans = nil
	}
	tlsConfig, err := settings.ClientTLS(os.Getenv("APP_CA_CERT"), "", "")
	if err != nil {
		return err
	}
	conn, err := grpc.NewClient(c.platform, grpc.WithTransportCredentials(credentials.NewTLS(tlsConfig)),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: c.keepalive, Timeout: c.timeout, PermitWithoutStream: true}),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(32<<20), grpc.MaxCallSendMsgSize(32<<20)))
	if err != nil {
		return err
	}
	defer conn.Close()
	listener, err := net.Listen("tcp", c.statusAddr)
	if err != nil {
		return err
	}
	defer listener.Close()
	life, stop := context.WithCancel(context.Background())
	defer stop()
	deviceCtx, stopDevices := context.WithCancel(life)
	defer stopDevices()
	taskCtx, stopTasks := context.WithCancel(life)
	defer stopTasks()
	platformCtx, stopPlatform := context.WithCancel(life)
	defer stopPlatform()
	unknown := model.State{Status: "UNKNOWN", Timestamp: model.Now()}
	tcp := drivers.NewTCP()
	g := &Gateway{id: c.id, logDir: settings.Env("GATEWAY_LOG_DIR", "./data/gateway/logs"), configDir: c.configDir, life: life, deviceCtx: deviceCtx, scheduler: scheduler.New(taskCtx, int(c.concurrency)),
		drivers:     map[string]drivers.Constructor{"TCP": tcp.Open, "MODBUS_TCP": drivers.Modbus, "MQTT": drivers.MQTT, "OPC_UA": drivers.OPCUA},
		connections: map[string]*connection{}, timeout: c.timeout, retry: c.retry, debounceDelay: c.debounce, archiveEvery: c.archiveEvery, archiveAge: c.archiveAge,
		stateCapacity: int(c.stateQueue), latestCapacity: int(c.latest), active: map[string]*connection{}, issues: map[string]model.Issue{},
		storage: model.Storage{Config: unknown, Collection: unknown, Log: unknown}, configFaults: map[string]string{}, collectionFaults: map[string]string{},
		latest: map[model.Key]model.Sample{}, historyQueue: make([]records.HistoryRecord, 0, c.historyQueue),
		statusQueue: make([]records.StatusRecord, 0, c.statusQueue)}
	stopLogging := g.startLogging(life)
	defer stopLogging()
	g.apply(cfg, version, plans)
	g.storageResult(true, "config", fileErrorCode(readErr, "FILE_READ_ERROR"), readErr)
	openStore := func(context.Context) {
		store, err := records.Open(filepath.Join(c.businessPath, "gateway.duckdb"), map[records.Table]records.Policy{
			records.History:       {Retention: time.Duration(c.historyDays) * 24 * time.Hour, Limit: c.historyLimit},
			records.StatusHistory: {Retention: time.Duration(c.stateDays) * 24 * time.Hour, Limit: c.stateLimit}})
		if err == nil {
			g.business.Store(store)
			g.scheduler.Remove("history.open")
		}
		g.storageResult(false, "open", databaseError(err, "COLLECTION_DB_OPEN_ERROR"), err)
	}
	openStore(ctx)
	if g.business.Load() == nil {
		g.scheduler.Schedule(scheduler.Task{ID: "history.open", Interval: g.retry, Run: openStore}, g.retry)
	}
	defer func() {
		if store := g.business.Load(); store != nil {
			store.Close()
		}
	}()
	g.scheduler.Schedule(scheduler.Task{ID: "history.write", Interval: time.Second, Run: g.writeBatch}, time.Second)
	g.scheduler.Schedule(scheduler.Task{ID: "history.archive", Interval: c.archiveEvery, Run: func(ctx context.Context) {
		if store := g.business.Load(); store != nil {
			err := store.Maintain(ctx, uint64(time.Now().Add(-g.archiveAge).UnixMilli()))
			if ctx.Err() == nil {
				g.storageResult(false, "archive", databaseError(err, "COLLECTION_DB_WRITE_ERROR"), err)
			}
		}
	}}, c.archiveEvery)
	retryDone := make(chan struct{})
	go func() { defer close(retryDone); g.retryConnections(deviceCtx) }()
	platformDone := make(chan struct{})
	go func() {
		defer close(platformDone)
		g.runStreams(platformCtx, pb.NewGatewayServiceClient(conn), c.token)
	}()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		s := g.snapshot()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": records.SnapshotRecord(c.id, s)})
	})
	web := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	webDone := make(chan error, 1)
	go func() { webDone <- web.Serve(listener) }()
	slog.Info("Gateway 已启动", "gateway", c.id, "status", listener.Addr(), "version", version)
	select {
	case <-ctx.Done():
	case err = <-webDone:
	}
	g.mu.Lock()
	g.closing = true
	if g.request != nil && !g.request.applying {
		g.request.cancel()
	}
	g.mu.Unlock()
	shutdown, complete := context.WithTimeout(context.Background(), c.shutdown)
	defer complete()
	_ = web.Shutdown(shutdown)
	stopDevices()
	<-retryDone
	// 平台流在最后一批上报完成前保持可用；关闭调度器阻止新任务进入。
	g.scheduler.Pause(shutdown)
	stopTasks()
	g.scheduler.Wait()
	g.reportCollection(shutdown)
	g.finishStates(shutdown)
	stopPlatform()
	<-platformDone
	g.queryWG.Wait()
	for _, co := range g.connections {
		co.cancel()
		if co.driver != nil {
			co.driver.Close()
		}
	}
	// 让写入协程完成当前事务，再排空已接收的剩余记录。

	g.writeBatch(shutdown)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
