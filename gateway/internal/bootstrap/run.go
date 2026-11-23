package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/diagnostics"
	grpcclient "github.com/yuzhiyi520/digital-twin-platform/gateway/internal/interfaces/grpc"
	httpapi "github.com/yuzhiyi520/digital-twin-platform/gateway/internal/interfaces/http"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
)

func Run(ctx context.Context) error {
	c, err := readSettings()
	if err != nil {
		return err
	}
	conn, err := grpcclient.Dial(c.platform, c.caCert, c.keepalive, c.timeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	listener, err := net.Listen("tcp", c.statusAddr)
	if err != nil {
		return err
	}
	defer listener.Close()
	// 退出信号触发分阶段停机，平台连接要等运行时交付最后一批上报再关闭。
	life := context.WithoutCancel(ctx)
	platformCtx, stopPlatform := context.WithCancel(life)
	defer stopPlatform()
	tasks := scheduler.New(life, int(c.concurrency))
	g := newGateway(life, c, tasks)
	stopLogging := diagnostics.StartLogging(life, c.logDir, g.LogWriteResult)
	defer stopLogging()
	version := g.Start(c.openHistory, c.archiveEvery, c.archiveAge)
	platformDone := make(chan struct{})
	go func() {
		defer close(platformDone)
		client := grpcclient.Client{
			ID:            c.id,
			LogDir:        c.logDir,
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
