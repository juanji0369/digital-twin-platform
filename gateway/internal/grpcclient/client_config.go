package grpcclient

import (
	"context"
	"errors"
	"log/slog"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/configuration"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

func (g *Client) watchVersion(ctx context.Context, c pb.GatewayServiceClient, connected func(), targets chan uint64) error {
	stream, err := c.WatchConfigVersion(ctx, &emptypb.Empty{})
	if err != nil {
		return err
	}
	// 等待服务端响应头，确认通知流已建立后再进入接收循环。
	if _, err = stream.Header(); err != nil {
		return err
	}
	connected()
	var targetVersion uint64
	for {
		r, err := stream.Recv()
		if err != nil {
			return err
		}
		// 同一条流只接受更高的目标版本，重复通知不会再次唤醒拉取。
		if r.Version <= targetVersion {
			continue
		}
		targetVersion = r.Version
		select {
		case <-targets:
		default:
		}
		targets <- targetVersion
	}
}

func (g *Client) SyncConfig(ctx context.Context, syncNow <-chan struct{}, targets <-chan uint64, read func(context.Context, *pb.ConfigReq, ...grpc.CallOption) (*pb.ConfigResp, error)) {
	for {
		select {
		case <-ctx.Done():
			return
		case target := <-targets:
			current := g.Runtime.Version()
			if target <= current {
				continue
			}
		case <-syncNow:
		}
		// 消费信号时读取本地版本，让同步期间到达的后续触发使用新基线。
		current := g.Runtime.Version()
		fetch := func(base uint64) error {
			attempt, cancel := context.WithTimeout(ctx, g.Timeout)
			defer cancel()
			response, err := read(attempt, &pb.ConfigReq{GatewayId: g.ID, Version: base, Timestamp: model.Now()})
			if err != nil {
				return err
			}
			if response == nil || response.BaseVersion != base {
				return errors.New("配置响应基础版本不匹配")
			}
			if response.Version == current && base == current {
				return nil
			}
			return g.Runtime.ApplyUpdate(ctx, current, response)
		}
		err := fetch(current)
		if current != 0 && errors.Is(err, configuration.ErrBaseline) {
			err = fetch(0)
		}
		// 失败记日志，后续通知、重连或定时触发时可再次同步。
		if err != nil && ctx.Err() == nil {
			slog.Warn("配置同步失败", "error", err)
		}
	}
}
