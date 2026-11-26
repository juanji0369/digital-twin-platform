package grpcclient

import (
	"context"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"

	"google.golang.org/protobuf/types/known/emptypb"
)

func (g *Client) reportSamples(ctx context.Context, c pb.GatewayServiceClient) error {
	st, err := c.ReportSamples(ctx)
	if err != nil {
		return err
	}
	if _, err = st.Header(); err != nil {
		return err
	}
	// 等服务端确认流可用后，再让运行时向新流交付采集批次。
	ch := make(chan collection.Batch)
	g.Runtime.SetSampleStream(ch)
	defer g.Runtime.SetSampleStream(nil)
	// 客户端流的服务端可在没有新采集时撤销凭据。
	// 用后台协程等待服务端终止流，主循环可以同时等采集批次和退出信号。
	done := make(chan error, 1)
	go func() { done <- st.RecvMsg(new(emptypb.Empty)) }()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-done:
			return err
		// 通过通道取得一批实时采样，序列化后由当前流发给平台。
		case r := <-ch:
			if err := st.Send(sampleReport(r)); err != nil {
				return err
			}
		}
	}
}

func sampleReport(batch collection.Batch) *pb.CollectionReportReq {
	r := &pb.CollectionReportReq{Timestamp: batch.Timestamp, Version: batch.Version}
	for id, points := range batch.Samples {
		group := &pb.DeviceSamples{DeviceId: id}
		for _, s := range points {
			p := &pb.ReportSample{PropertyId: s.PropertyID}
			// 按采样结果选择错误码或数值字段，按配置保留 float32 或 float64 精度。
			switch {
			case s.Code != "":
				p.Result = &pb.ReportSample_Code{Code: s.Code}
			case s.TransformType == "float64":
				p.Result = &pb.ReportSample_ValueFloat64{ValueFloat64: *s.Value}
			default:
				p.Result = &pb.ReportSample_Value{Value: float32(*s.Value)}
			}
			group.Samples = append(group.Samples, p)
		}
		r.Devices = append(r.Devices, group)
	}
	return r
}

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
