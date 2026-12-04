package bootstrap

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	pb "github.com/juanji0369/digital-twin-platform/api/gatewayrpc"
	"github.com/juanji0369/digital-twin-platform/app/internal/accounts"
	"github.com/juanji0369/digital-twin-platform/app/internal/audit"
	"github.com/juanji0369/digital-twin-platform/app/internal/configuration/application"
	"github.com/juanji0369/digital-twin-platform/app/internal/configuration/domain"
	conf "github.com/juanji0369/digital-twin-platform/app/internal/configuration/infrastructure"
	"github.com/juanji0369/digital-twin-platform/app/internal/connectivity"
	"github.com/juanji0369/digital-twin-platform/app/internal/exceptions"
	"github.com/juanji0369/digital-twin-platform/app/internal/gatewayview"
	grpcapi "github.com/juanji0369/digital-twin-platform/app/internal/interfaces/grpc"
	httpapi "github.com/juanji0369/digital-twin-platform/app/internal/interfaces/http"
	"github.com/juanji0369/digital-twin-platform/app/internal/storage"
	"github.com/juanji0369/digital-twin-platform/internal/settings"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
)

func Run(ctx context.Context) error {
	certPath, keyPath := os.Getenv("APP_TLS_CERT"), os.Getenv("APP_TLS_KEY")
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return fmt.Errorf("读取 App TLS 证书：%w", err)
	}
	// 准备 HTTPS 和 gRPC 共用的服务端证书配置，后续给两个服务各传一份副本。
	tlsConfig := &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	timeout, err := settings.Millis("APP_REQUEST_TIMEOUT_MS", 3000)
	if err != nil {
		return err
	}
	keepaliveEvery, err := settings.Millis("APP_KEEPALIVE_MS", 30000)
	if err != nil {
		return err
	}
	cleanupEvery, err := settings.Millis("APP_ARCHIVE_INTERVAL_MS", 60000)
	if err != nil {
		return err
	}
	days, err := settings.Number("APP_EVENT_RETENTION_DAYS", 7)
	if err != nil || days > 36500 {
		return fmt.Errorf("APP_EVENT_RETENTION_DAYS 需要 1 至 36500")
	}
	limit, err := settings.Number("APP_EVENT_RECORD_LIMIT", 1000000)
	if err != nil {
		return err
	}
	static := settings.Env("APP_WEB_PATH", "./frontend/dist")
	if _, err = os.Stat(filepath.Join(static, "index.html")); err != nil {
		return fmt.Errorf("读取 Web 构建：%w", err)
	}
	events, err := storage.Open(ctx, os.Getenv("APP_DATABASE_URL"), days, limit, timeout)
	if err != nil {
		return err
	}
	defer events.DB.Close()
	repo, err := conf.New(events.DB)
	if err != nil {
		return err
	}
	users, err := accounts.New(os.Getenv("APP_ADMIN_USERNAME"), os.Getenv("APP_ADMIN_PASSWORD_HASH"), os.Getenv("APP_JWT_SECRET"))
	if err != nil {
		return err
	}

	registry, err := repo.Registrations(ctx)
	if err != nil {
		return err
	}
	auditing := audit.New(events, timeout)
	defer auditing.Close()
	queries := application.NewQueries(repo)
	logger := exceptions.NewLogger()
	defer logger.Close()
	sessions := connectivity.New(timeout, auditing.PublishDevice, logger.Publish)
	receiver := gatewayview.NewReceiver(&sessions.Events, auditing)
	writes := gatewayview.SubscribeHistory(&sessions.Events, events, timeout)
	defer writes()
	sessions.Events.Diagnostics.Subscribe(func(l gatewayview.DiagnosticLog) { auditing.Diagnostic(l.Gateway, l.Timestamp, l.Line) })
	// 重建每个已登记网关的凭据摘要和大屏视图，使 App 重启后也能列出尚未重连的网关。
	for _, item := range registry {
		v, _, e := queries.PublishedSnapshot(ctx, item.ID)
		if e != nil {
			return e
		}
		sessions.Register(item.ID, v, item.Digest)
	}
	configEvents := &domain.ConfigurationEvents{}
	config := application.New(repo, configEvents, auditing.Publish)
	defer config.Close()
	sessions.SubscribeConfiguration(configEvents)
	mux := http.NewServeMux()
	httpapi.New(config, sessions, auditing, users, events).Register(mux)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"code":404,"message":"接口不存在"}`, 404)
	})
	assets := http.FileServer(http.Dir(static))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// 直接打开管理页或大屏地址时返回前端入口，由浏览器加载对应页面。脚本和图片仍按文件路径读取。
		path := strings.TrimSuffix(r.URL.Path, "/")
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && (path == "/dashboard" || path == "/login" || path == "/management" || strings.HasPrefix(path, "/management/")) {
			http.ServeFile(w, r, filepath.Join(static, "index.html"))
			return
		}
		assets.ServeHTTP(w, r)
	})
	httpAddress := settings.Env("APP_HTTP_ADDR", "127.0.0.1:8443")
	rpcAddress := settings.Env("APP_GRPC_ADDR", "127.0.0.1:9443")
	webListener, err := net.Listen("tcp", httpAddress)
	if err != nil {
		return err
	}
	defer webListener.Close()
	rpcListener, err := net.Listen("tcp", rpcAddress)
	if err != nil {
		return err
	}
	defer rpcListener.Close()
	rpcServer := grpc.NewServer(grpc.Creds(credentials.NewTLS(tlsConfig.Clone())),
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: keepaliveEvery, Timeout: 10 * time.Second}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 5 * time.Second}),
		grpc.MaxRecvMsgSize(32<<20), grpc.MaxSendMsgSize(32<<20))
	pb.RegisterGatewayServiceServer(rpcServer, grpcapi.New(sessions, queries.GatewayDelta, receiver))
	web := &http.Server{Handler: mux, TLSConfig: tlsConfig.Clone(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 90 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	// 分别启动 HTTPS 和 gRPC。退出时用缓冲通道接住两边的返回结果，避免协程卡在回传上。
	errs := make(chan error, 2)
	go func() { errs <- rpcServer.Serve(rpcListener) }()
	go func() { errs <- web.ServeTLS(webListener, "", "") }()
	slog.Info("App 已启动", "https", webListener.Addr(), "grpc", rpcListener.Addr())
	maintenance, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(cleanupEvery)
		defer ticker.Stop()
		// 时间保留由 TimescaleDB 执行。App 定期按日期清理超过数量上限的事件。
		for {
			if err := events.Maintain(maintenance); err != nil && maintenance.Err() == nil {
				slog.Error("App 事件清理失败", "error", err)
			}
			select {
			case <-maintenance.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	// 任一服务退出或进程收到停止信号时，先取消事件清理任务并等待它结束。
	select {
	case <-ctx.Done():
	case err = <-errs:
	}
	stop()
	<-done
	// 先结束网关长连接，再限时等待正在处理的 HTTP 请求退出，最后由 defer 关闭数据库。
	rpcServer.Stop()
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if e := web.Shutdown(shutdown); e != nil {
		_ = web.Close()
	}
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, grpc.ErrServerStopped) {
		return nil
	}
	return err
}
