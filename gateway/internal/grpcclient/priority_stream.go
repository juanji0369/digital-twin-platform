package grpcclient

import (
	"context"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

func (g *Client) priorityStream(ctx context.Context, c pb.GatewayServiceClient) error {
	ctx, end := context.WithCancelCause(ctx)
	cancel := func() { end(context.Canceled) }
	defer cancel()
	st, err := c.ReportPrioritySamples(ctx)
	if err != nil {
		return err
	}
	if _, err = st.Header(); err != nil {
		return err
	}
	receipts, ended := receive(ctx, st.Recv)
	// 一个上报任务顺序提交批次。迟来的回执仅可确认同一批次。
	g.priority.set(func(parent context.Context, r *pb.CollectionReportReq) error {
		id := model.ID()
		if err := sendWithin(parent, g.Timeout, cancel, func() error { return st.Send(&pb.PrioritySampleReport{BatchId: id, Report: r}) }); err != nil {
			return err
		}
		wait, stop := context.WithTimeout(parent, g.Timeout)
		defer stop()
		for {
			select {
			case <-wait.Done():
				return wait.Err()
			case <-ctx.Done():
				return context.Cause(ctx)
			case receipt := <-receipts:
				if receipt.BatchId == id {
					return nil
				}
			}
		}
	})
	defer g.priority.set(nil)
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case err := <-ended:
		end(err)
		return err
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
