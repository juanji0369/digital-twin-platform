package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/diagnostics"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/grpcclient"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/statushttp"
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
	// 先绑定状态端口，端口不可用时直接结束启动，避免只启动部分服务。
	listener, err := net.Listen("tcp", c.statusAddr)
	if err != nil {
		return err
	}
	defer listener.Close()
	// 退出信号触发分阶段停机，平台连接要等运行时交付最后一批上报再关闭。
	life, stopLife := context.WithCancel(context.WithoutCancel(ctx))
	defer stopLife()
	platformCtx, stopPlatform := context.WithCancel(life)
	defer stopPlatform()
	tasks := scheduler.New(life, int(c.concurrency))
	g := newGateway(life, c, tasks)
	client := grpcclient.Client{ID: c.id, Timeout: c.timeout, Retry: c.retry, Scheduler: tasks, Runtime: g, Cache: g.Cache, Logs: make(chan *pb.DiagnosticLog)}
	g.Reports = &client
	stopLogging := diagnostics.StartLogging(c.logDir, client.Diagnostic)
	defer stopLogging()
	version := g.Start()
	platformDone := make(chan struct{})
	go func() {
		defer close(platformDone)
		client.Run(platformCtx, pb.NewGatewayServiceClient(conn), c.token)
	}()
	web := &http.Server{Handler: statushttp.Handler(c.id, g.Snapshot), ReadHeaderTimeout: 5 * time.Second}
	// HTTP 服务也在后台运行。容量为一的通道允许它在主流程停机时独立返回。
	webDone := make(chan error, 1)
	go func() { webDone <- web.Serve(listener) }()
	slog.Info("Gateway 已启动", "gateway", c.id, "status", listener.Addr(), "version", version)
	select {
	case <-ctx.Done():
	case err = <-webDone:
	}
	// 原上下文已可能被信号取消，另起一个带超时的上下文给清理操作。
	shutdown, complete := context.WithTimeout(context.Background(), c.shutdown)
	defer complete()
	// 先停止本地 HTTP 请求，再用仍可用的平台流交付最后一批上报。
	_ = web.Shutdown(shutdown)
	g.Drain(shutdown)
	// 运行时交付完上报后取消平台流，并等配置同步和远程查询退出再关闭本地资源。
	stopPlatform()
	<-platformDone
	g.Close(shutdown)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
