package bootstrap

import (
	"context"
	"errors"
	"fmt"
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
	// 停机信号开始计时。平台流、补传写入和日志关闭共用这段宽限时间。
	requested, requestStop := context.WithCancel(ctx)
	defer requestStop()
	life, forceStop := context.WithCancel(context.WithoutCancel(ctx))
	defer forceStop()
	done := make(chan error, 1)
	go func() { done <- serve(requested, requestStop, life, c) }()
	select {
	case err := <-done:
		return err
	case <-requested.Done():
	}
	timer := time.NewTimer(c.shutdown)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		// 驱动关闭或磁盘同步可能阻塞在系统调用中。到期后取消后台工作，主流程直接返回。
		return fmt.Errorf("网关停机超过 %s: %w", c.shutdown, context.DeadlineExceeded)
	}
}

func serve(requested context.Context, requestStop context.CancelFunc, life context.Context, c config) error {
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
	case <-requested.Done():
	case err = <-webDone:
		requestStop()
	}
	// 先停止本地 HTTP 请求，再用仍可用的平台流交付最后一批上报。
	_ = web.Shutdown(life)
	g.Drain(life)
	// 运行时交付完上报后取消平台流，并等配置同步和远程查询退出再关闭本地资源。
	stopPlatform()
	<-platformDone
	g.Close(life)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
