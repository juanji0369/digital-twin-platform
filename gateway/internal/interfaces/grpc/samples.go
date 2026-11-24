package grpcclient

import (
	"context"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"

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
	for _, s := range batch.Samples {
		p := &pb.ReportSample{DeviceId: s.DeviceID, PropertyId: s.PropertyID}
		// 按采样结果选择错误码或数值字段，按配置保留 float32 或 float64 精度。
		switch {
		case s.Code != "":
			p.Result = &pb.ReportSample_Code{Code: s.Code}
		case s.TransformType == "float64":
			p.Result = &pb.ReportSample_ValueFloat64{ValueFloat64: *s.Value}
		default:
			p.Result = &pb.ReportSample_Value{Value: float32(*s.Value)}
		}
		r.Samples = append(r.Samples, p)
	}
	return r
}
