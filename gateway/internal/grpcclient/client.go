package grpcclient

import (
	"context"
	"log/slog"
	"sync"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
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
	SetSampleStream(chan collection.Batch)
	SetStatusStream(chan model.Snapshot) model.Snapshot
}

type Client struct {
	ID, LogDir     string
	Retry, Timeout time.Duration
	StateCapacity  int
	Scheduler      *scheduler.Scheduler
	Runtime        Runtime
	Store          func() *records.Store
	LogRead        func(string)
}

func (g *Client) Run(ctx context.Context, c pb.GatewayServiceClient, token string) {
	// 给所有平台 RPC 附上网关身份和凭据。子上下文会继承这些元数据。
	ctx = metadata.AppendToOutgoingContext(ctx, "gateway-id", g.ID, "gateway-token", token)
	// 通道只存唤醒信号。多次触发可合并成一次待处理同步。
	syncNow := make(chan struct{}, 1)
	wake := func() {
		select {
		case syncNow <- struct{}{}:
		default:
		}
	}
	// 启动时先发出同步信号，此后每 30 秒再触发一次。
	wake()
	g.Scheduler.Schedule(scheduler.Task{ID: "config.sync", Interval: 30 * time.Second, Run: func(context.Context) { wake() }}, 30*time.Second)
	defer g.Scheduler.Remove("config.sync")
	var wg sync.WaitGroup
	// 单独启动一个配置同步协程，逐次处理请求，避免多条推送同时更新本地配置。
	wg.Go(func() { g.SyncConfig(ctx, syncNow, c.GetConfigDelta) })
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
	reconnect(func(ctx context.Context) error { return g.watchVersion(ctx, c, wake) })
	reconnect(func(ctx context.Context) error { return g.reportSamples(ctx, c) })
	reconnect(func(ctx context.Context) error { return g.syncStatus(ctx, c) })
	reconnect(func(ctx context.Context) error { return g.queryHistory(ctx, c) })
	reconnect(func(ctx context.Context) error { return g.accessLogFiles(ctx, c) })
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
