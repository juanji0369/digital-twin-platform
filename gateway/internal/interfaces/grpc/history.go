package grpcclient

import (
	"context"
	"errors"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (g *Client) queryHistory(ctx context.Context, c pb.GatewayServiceClient) error {
	st, err := c.QueryHistory(ctx)
	if err != nil {
		return err
	}
	for {
		q, err := st.Recv()
		if err != nil {
			return err
		}
		out := g.query(ctx, q)
		if err = st.Send(out); err != nil {
			return err
		}
	}
}

func (g *Client) query(parent context.Context, m *pb.AppHistoryMessage) *pb.GatewayHistoryMessage {
	ctx, cancel := context.WithTimeout(parent, g.Timeout)
	defer cancel()
	r := &pb.GatewayHistoryMessage{RequestId: m.RequestId}
	store := g.Store()
	if store == nil {
		r.Code = uint32(codes.Unavailable)
		return r
	}
	var err error
	switch b := m.Body.(type) {
	case *pb.AppHistoryMessage_HistoryReq:
		q := b.HistoryReq
		if m.RequestId == "" || q.GetPage() == 0 || q.GetTimestamp() == 0 {
			r.Code = uint32(codes.InvalidArgument)
			return r
		}
		f := records.Filter{Device: q.DeviceId, Properties: q.PropertyIds, From: q.From, To: q.To, Size: q.PageSize, Page: q.Page}
		var p records.Page[records.HistoryRecord]
		p, err = store.History(ctx, f)
		if err == nil {
			out := &pb.HistoryResp{Timestamp: model.Now(), Page: p.Page, PageSize: p.Size, Total: p.Total}
			for _, row := range p.Data {
				out.List = append(out.List, wire.Sample(row.Sample))
			}
			r.Body = &pb.GatewayHistoryMessage_HistoryResp{HistoryResp: out}
		}
	case *pb.AppHistoryMessage_StatusHistoryReq:
		q := b.StatusHistoryReq
		if m.RequestId == "" || q.GetPage() == 0 || q.GetTimestamp() == 0 {
			r.Code = uint32(codes.InvalidArgument)
			return r
		}
		var p records.Page[records.StatusRecord]
		p, err = store.StatusHistory(ctx, records.Filter{From: q.From, To: q.To, Size: q.PageSize, Page: q.Page})
		if err == nil {
			out := &pb.StatusHistoryResp{Timestamp: model.Now(), Page: p.Page, PageSize: p.Size, Total: p.Total}
			for _, row := range p.Data {
				gateway := row.GatewayID
				if gateway == "" {
					gateway = g.ID
				}
				item := &pb.StatusResp{GatewayId: gateway, Timestamp: row.Timestamp, Version: row.Version, Status: wire.HistoryStatus(row.Status)}
				out.List = append(out.List, item)
			}
			r.Body = &pb.GatewayHistoryMessage_StatusHistoryResp{StatusHistoryResp: out}
		}
	default:
		err = records.ErrFilter
	}
	if err != nil {
		switch {
		case errors.Is(err, records.ErrFilter):
			r.Code = uint32(codes.InvalidArgument)
		case ctx.Err() != nil:
			r.Code = uint32(status.FromContextError(ctx.Err()).Code())
		default:
			r.Code = uint32(codes.Internal)
		}
	}
	return r
}
