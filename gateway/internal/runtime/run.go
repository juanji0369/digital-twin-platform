package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/configuration"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/diagnostics"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/history"
	grpcclient "github.com/yuzhiyi520/digital-twin-platform/gateway/internal/interfaces/grpc"
	httpapi "github.com/yuzhiyi520/digital-twin-platform/gateway/internal/interfaces/http"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/status"
	"github.com/yuzhiyi520/digital-twin-platform/internal/settings"
)

func Run(ctx context.Context) error {
	c, err := readSettings()
	if err != nil {
		return err
	}
	cfg, version, readErr := configuration.Load(c.configDir, c.id)
	plans, err := configuration.Prepare(cfg)
	if err != nil {
		readErr = fmt.Errorf("%w: %v", configuration.ErrInvalid, err)
		cfg = configuration.Empty(c.id)
		version = 0
		plans = nil
	}
	conn, err := grpcclient.Dial(c.platform, os.Getenv("APP_CA_CERT"), c.keepalive, c.timeout)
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
	tcp := drivers.NewTCP()
	g := &Gateway{
		status:        status.NewTracker(),
		id:            c.id,
		configDir:     c.configDir,
		timeout:       c.timeout,
		retry:         c.retry,
		debounceDelay: c.debounce,
		stateCapacity: int(c.stateQueue),
		deviceCtx:     deviceCtx,
		scheduler:     scheduler.New(taskCtx, int(c.concurrency)),
		drivers: map[string]drivers.Constructor{
			"TCP":        tcp.Open,
			"MODBUS_TCP": drivers.Modbus,
			"MQTT":       drivers.MQTT,
			"OPC_UA":     drivers.OPCUA,
		},
		connections: map[string]*connection{},
		active:      map[string]*connection{},
		samples:     collection.NewBuffer(int(c.latest)),
		history:     history.NewBuffer(int(c.historyQueue), int(c.statusQueue)),
	}
	logDir := settings.Env("GATEWAY_LOG_DIR", "./data/gateway/logs")
	stopLogging := diagnostics.StartLogging(life, logDir, func(code string) { g.setLogState(false, code) })
	defer stopLogging()
	g.apply(cfg, version, plans)
	g.storageResult(true, "config", configuration.ErrorCode(readErr, "FILE_READ_ERROR"), readErr)
	g.startHistory(ctx, c)
	defer func() {
		if store := g.business.Load(); store != nil {
			store.Close()
		}
	}()
	retryDone := make(chan struct{})
	go func() { defer close(retryDone); g.retryConnections(deviceCtx) }()
	platformDone := make(chan struct{})
	go func() {
		defer close(platformDone)
		client := grpcclient.Client{
			ID:            c.id,
			LogDir:        logDir,
			Timeout:       c.timeout,
			Retry:         c.retry,
			StateCapacity: g.stateCapacity,
			Scheduler:     g.scheduler,
			Runtime:       g,
			Store:         g.business.Load,
			LogRead:       func(code string) { g.setLogState(true, code) },
		}
		client.Run(platformCtx, pb.NewGatewayServiceClient(conn), c.token)
	}()
	web := &http.Server{Handler: httpapi.Handler(c.id, g.Snapshot), ReadHeaderTimeout: 5 * time.Second}
	webDone := make(chan error, 1)
	go func() { webDone <- web.Serve(listener) }()
	slog.Info("Gateway 已启动", "gateway", c.id, "status", listener.Addr(), "version", version)
	select {
	case <-ctx.Done():
	case err = <-webDone:
	}
	g.mu.Lock()
	g.closing = true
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
