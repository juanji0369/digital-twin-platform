package runtime

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/diagnostics"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	grpcclient "github.com/yuzhiyi520/digital-twin-platform/gateway/internal/interfaces/grpc"
	httpapi "github.com/yuzhiyi520/digital-twin-platform/gateway/internal/interfaces/http"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
	"github.com/yuzhiyi520/digital-twin-platform/internal/settings"
)

func Run(ctx context.Context) error {
	c, err := readSettings()
	if err != nil {
		return err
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
	platformCtx, stopPlatform := context.WithCancel(life)
	defer stopPlatform()
	tasks := scheduler.New(life, int(c.concurrency))
	g := newGateway(life, c, tasks)
	logDir := settings.Env("GATEWAY_LOG_DIR", "./data/gateway/logs")
	stopLogging := diagnostics.StartLogging(life, logDir, g.LogWriteResult)
	defer stopLogging()
	version := g.Start(c.openHistory, c.archiveEvery, c.archiveAge)
	platformDone := make(chan struct{})
	go func() {
		defer close(platformDone)
		client := grpcclient.Client{
			ID:            c.id,
			LogDir:        logDir,
			Timeout:       c.timeout,
			Retry:         c.retry,
			StateCapacity: int(c.stateQueue),
			Scheduler:     tasks,
			Runtime:       g,
			Store:         g.HistoryStore,
			LogRead:       g.LogReadResult,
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
	shutdown, complete := context.WithTimeout(context.Background(), c.shutdown)
	defer complete()
	_ = web.Shutdown(shutdown)
	g.Drain(shutdown)
	stopPlatform()
	<-platformDone
	g.Close(shutdown)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func newGateway(ctx context.Context, c config, tasks *scheduler.Scheduler) *Gateway {
	tcp := drivers.NewTCP()
	return New(ctx, Options{
		ID:                    c.id,
		ConfigDir:             c.configDir,
		Timeout:               c.timeout,
		Retry:                 c.retry,
		DebounceDelay:         c.debounce,
		StateCapacity:         int(c.stateQueue),
		SampleCapacity:        int(c.latest),
		HistoryCapacity:       int(c.historyQueue),
		StatusHistoryCapacity: int(c.statusQueue),
	}, tasks, map[string]drivers.Constructor{
		"TCP":        tcp.Open,
		"MODBUS_TCP": drivers.Modbus,
		"MQTT":       drivers.MQTT,
		"OPC_UA":     drivers.OPCUA,
	})
}

func (c config) openHistory() (*records.Store, error) {
	return records.Open(filepath.Join(c.businessPath, "gateway.duckdb"), map[records.Table]records.Policy{
		records.History:       {Retention: time.Duration(c.historyDays) * 24 * time.Hour, Limit: c.historyLimit},
		records.StatusHistory: {Retention: time.Duration(c.stateDays) * 24 * time.Hour, Limit: c.stateLimit},
	})
}
