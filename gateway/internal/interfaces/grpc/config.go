package grpcclient

import (
	"context"
	"errors"
	"log/slog"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

func (g *Client) watchVersion(ctx context.Context, c pb.GatewayServiceClient, wake func()) error {
	stream, err := c.WatchConfigVersion(ctx, &emptypb.Empty{})
	if err != nil {
		return err
	}
	// 等待服务端响应头，确认通知流已建立后再进入接收循环。
	if _, err = stream.Header(); err != nil {
		return err
	}
	// 每次通知流重新就绪后主动拉取一次，以补齐掉线期间错过的配置变化。
	wake()
	for {
		r, err := stream.Recv()
		if err != nil {
			return err
		}
		_, version := g.Runtime.CurrentConfig()
		// 平台恢复到较低版本时也需要同步，因此只比较是否相等。
		if r.Version != version {
			wake()
		}
	}
}

func (g *Client) SyncConfig(ctx context.Context, syncNow <-chan struct{}, read func(context.Context, *pb.ConfigReq, ...grpc.CallOption) (*pb.ConfigResp, error)) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-syncNow:
			// 消费信号时读取本地版本，让同步期间到达的后续触发使用新基线。
			cfg, v := g.Runtime.CurrentConfig()
			// 每轮拉取单独限时，请求携带上面刚读到的本地版本。请求结束后立即释放计时资源。
			attempt, cancel := context.WithTimeout(ctx, g.Timeout)
			r, err := read(attempt, &pb.ConfigReq{GatewayId: g.ID, Version: v, Timestamp: model.Now()})
			cancel()
			// 先确认响应针对本次基线，再套用配置响应。
			if err == nil && r.BaseVersion != v {
				err = errors.New("配置响应基础版本不匹配")
			}
			// 版本有变化才应用响应。平台回退时由配置响应携带全量数据。
			if err == nil && r.Version != v {
				// 先将增量合成完整配置，或从全量响应直接得到完整配置，再交给运行时校验和应用。
				var next model.Configuration
				next, err = wire.ApplyConfig(cfg, v, r)
				if err == nil && ctx.Err() == nil {
					err = g.Runtime.ApplyConfig(ctx, next, r.Version)
				}
			}
			// 失败记日志，后续通知、重连或定时触发时可再次同步。
			if err != nil && ctx.Err() == nil {
				slog.Warn("配置同步失败", "error", err)
			}
		}
	}
}
