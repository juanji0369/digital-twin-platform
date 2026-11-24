package grpcclient

import (
	"context"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
)

func (g *Client) syncStatus(ctx context.Context, c pb.GatewayServiceClient) error {
	st, err := c.SyncStatus(ctx)
	if err != nil {
		return err
	}
	if _, err = st.Header(); err != nil {
		return err
	}
	// 给新状态流绑定缓冲通道，退出时解绑。运行时可在流读取前先投递快照。
	updates := make(chan model.Snapshot, g.StateCapacity)
	s := g.Runtime.SetStatusStream(updates)
	defer g.Runtime.SetStatusStream(nil)
	send := func(s model.Snapshot) error {
		return st.Send(&pb.GatewayStatusMessage{Body: &pb.GatewayStatusMessage_StatusReportReq{StatusReportReq: &pb.StatusReportReq{GatewayId: g.ID, Timestamp: s.Timestamp, Version: s.Version, Status: wire.Runtime(s.Status)}}})
	}
	// 新流先同步当前状态，再发送变化和查询响应。
	if err = send(s); err != nil {
		return err
	}
	// 主循环是这条流唯一的发送者，统一处理状态变更和平台查询。
	requests, errs := receive(ctx, st.Recv)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-errs:
			return err
		case s := <-updates:
			if err := send(s); err != nil {
				return err
			}
		case q := <-requests:
			// 平台主动查询读取即时快照，响应回显该次查询的请求标识。
			s := g.Runtime.Snapshot()
			if err = st.Send(&pb.GatewayStatusMessage{RequestId: q.RequestId, Body: &pb.GatewayStatusMessage_StatusResp{StatusResp: &pb.StatusResp{GatewayId: g.ID, Timestamp: s.Timestamp, Version: s.Version, Status: wire.Runtime(s.Status)}}}); err != nil {
				return err
			}
		}
	}
}

func receive[T any](ctx context.Context, recv func() (T, error)) (<-chan T, <-chan error) {
	messages := make(chan T)
	errs := make(chan error, 1)
	// 阻塞收包在独立协程执行，主循环才能同时处理主动上报。
	go func() {
		for {
			m, err := recv()
			if err != nil {
				errs <- err
				return
			}
			// 消息暂时无人接收时仍监听取消信号，断流后后台协程可以退出。
			select {
			case messages <- m:
			case <-ctx.Done():
				return
			}
		}
	}()
	return messages, errs
}
