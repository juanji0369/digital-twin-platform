package grpcclient

import (
	"context"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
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
	updates := make(chan model.Snapshot, g.StateCapacity)
	s := g.Runtime.SetStatusStream(updates)
	defer g.Runtime.SetStatusStream(nil)
	send := func(s model.Snapshot) error {
		return st.Send(&pb.GatewayStatusMessage{Body: &pb.GatewayStatusMessage_StatusReportReq{StatusReportReq: &pb.StatusReportReq{GatewayId: g.ID, Timestamp: s.Timestamp, Version: s.Version, Status: wire.Runtime(s.Status)}}})
	}
	if err = send(s); err != nil {
		return err
	}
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
	go func() {
		for {
			m, err := recv()
			if err != nil {
				errs <- err
				return
			}
			select {
			case messages <- m:
			case <-ctx.Done():
				return
			}
		}
	}()
	return messages, errs
}
