package grpcclient

import (
	"context"
	"log/slog"
	"sync"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/spool"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/settings"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
)

type Runtime interface {
	CurrentConfig() (model.Configuration, uint64)
	ApplyConfig(context.Context, model.Configuration, uint64) error
	Snapshot() model.Snapshot
	CacheResult(string, error)
	ReportCurrentSnapshot(context.Context)
}

type Client struct {
	ID             string
	Retry, Timeout time.Duration
	samples        outlet[pb.CollectionReportReq]
	priority       outlet[pb.CollectionReportReq]
	snapshots      outlet[pb.StatusReportReq]
	Logs           chan *pb.DiagnosticLog
	Scheduler      *scheduler.Scheduler
	Runtime        Runtime
	Cache          *spool.Store
}

func (g *Client) Run(ctx context.Context, c pb.GatewayServiceClient, token string) {
	// 给所有平台 RPC 附上网关身份和凭据。子上下文会继承这些元数据。
	ctx = metadata.AppendToOutgoingContext(ctx, "gateway-id", g.ID, "gateway-token", token)
	// 首次及定时拉取使用独立信号，版本通知只保留最新目标。
	targets := make(chan uint64, 1)
	syncNow := make(chan struct{}, 1)
	wake := func() {
		select {
		case syncNow <- struct{}{}:
		default:
		}
	}
	// 通知流接通时立即同步，定时任务补拉遗漏的配置。
	g.Scheduler.Schedule(scheduler.Task{ID: "config.sync", Interval: 30 * time.Second, Run: func(context.Context) { wake() }}, 30*time.Second)
	defer g.Scheduler.Remove("config.sync")
	var wg sync.WaitGroup
	// 单独启动一个配置同步协程，逐次处理请求，避免多条推送同时更新本地配置。
	wg.Go(func() { g.SyncConfig(ctx, syncNow, targets, c.GetConfigDelta) })
	reconnect := func(open func(context.Context) error) {
		wg.Go(func() {
			for ctx.Err() == nil {
				// 每次连接有独立上下文，断流时取消该流的后台收包和待处理请求。
				child, cancel := context.WithCancel(ctx)
				err := open(child)
				cancel()
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					slog.Warn("网关业务流结束", "error", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(g.Retry):
				}
			}
		})
	}
	// 每条业务流独立运行和重连。一条流中断时，其余流可以继续工作。
	reconnect(func(ctx context.Context) error { return g.watchVersion(ctx, c, wake, targets) })
	reconnect(func(ctx context.Context) error { return live(ctx, c.ReportSamples, &g.samples, g.Timeout, nil) })
	reconnect(func(ctx context.Context) error { return g.syncStatus(ctx, c) })
	reconnect(func(ctx context.Context) error { return historical(ctx, g, c.ReportHistoricalSamples, spool.Samples) })
	reconnect(func(ctx context.Context) error {
		return historical(ctx, g, c.ReportHistoricalStatusSnapshots, spool.Snapshots)
	})
	reconnect(func(ctx context.Context) error { return g.priorityStream(ctx, c) })
	reconnect(func(ctx context.Context) error {
		return live(ctx, c.ReportStatusSnapshots, &g.snapshots, g.Timeout, func() { g.Runtime.ReportCurrentSnapshot(ctx) })
	})
	reconnect(func(ctx context.Context) error { return g.diagnosticStream(ctx, c) })
	wg.Wait()
}

func Dial(address, caPath string, keepaliveInterval, timeout time.Duration) (*grpc.ClientConn, error) {
	tlsConfig, err := settings.ClientTLS(caPath, "", "")
	if err != nil {
		return nil, err
	}
	// 建立带 TLS 校验的 gRPC 客户端。空闲时也允许保活，并把收发消息上限设为 32 MiB。
	return grpc.NewClient(address, grpc.WithTransportCredentials(credentials.NewTLS(tlsConfig)),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: keepaliveInterval, Timeout: timeout, PermitWithoutStream: true}),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(32<<20), grpc.MaxCallSendMsgSize(32<<20)))
}
