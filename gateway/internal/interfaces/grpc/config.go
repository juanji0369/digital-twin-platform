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
	if _, err = stream.Header(); err != nil {
		return err
	}
	wake()
	for {
		r, err := stream.Recv()
		if err != nil {
			return err
		}
		_, version := g.Runtime.CurrentConfig()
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
			cfg, v := g.Runtime.CurrentConfig()
			attempt, cancel := context.WithTimeout(ctx, g.Timeout)
			r, err := read(attempt, &pb.ConfigReq{GatewayId: g.ID, Version: v, Timestamp: model.Now()})
			cancel()
			if err == nil && r.BaseVersion != v {
				err = errors.New("配置响应基础版本不匹配")
			}
			if err == nil && r.Version != v {
				var next model.Configuration
				next, err = wire.ApplyConfig(cfg, v, r)
				if err == nil && ctx.Err() == nil {
					err = g.Runtime.ApplyConfig(ctx, next, r.Version)
				}
			}
			if err != nil && ctx.Err() == nil {
				slog.Warn("配置同步失败", "error", err)
			}
		}
	}
}
