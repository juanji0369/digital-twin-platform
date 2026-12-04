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
	for {
		m, err := st.Recv()
		if err != nil {
			return err
		}
		s := g.Runtime.Snapshot()
		if err = st.Send(&pb.GatewayStatusMessage{RequestId: m.RequestId, StatusResp: &pb.StatusResp{GatewayId: g.ID, Timestamp: s.Timestamp, Version: s.Version, Status: wire.Runtime(s.Status)}}); err != nil {
			return err
		}
	}
}

func (g *Client) diagnosticStream(ctx context.Context, c pb.GatewayServiceClient) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	st, err := c.ReportDiagnosticLogs(ctx)
	if err != nil {
		return err
	}
	if _, err = st.Header(); err != nil {
		return err
	}
	done := streamEnd(st)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-done:
			return err
		case m := <-g.Logs:
			if err = sendWithin(ctx, g.Timeout, cancel, func() error { return st.Send(m) }); err != nil {
				return err
			}
		}
	}
}

func (g *Client) Diagnostic(line string) {
	select {
	case g.Logs <- &pb.DiagnosticLog{Timestamp: model.Now(), JsonLine: line}:
	default:
	}
}
