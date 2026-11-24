package grpcclient

import (
	"context"
	"errors"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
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
	// 网关打开双向流后，逐条处理平台发来的查询，并在同一条流上返回结果。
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
	// 回显请求 ID，让平台把结果交还给发起该次查询的调用方。
	r := &pb.GatewayHistoryMessage{RequestId: m.RequestId}
	store := g.Store()
	// 历史库还在打开或重试时，返回暂不可用，让历史流继续接收请求。
	if store == nil {
		r.Code = uint32(codes.Unavailable)
		return r
	}
	var err error
	// 采集历史支持设备和采集项过滤，状态历史只按时间与分页查询。
	switch b := m.Body.(type) {
	case *pb.AppHistoryMessage_HistoryReq:
		q := b.HistoryReq
		if m.RequestId == "" || q.GetPage() == 0 || q.GetTimestamp() == 0 {
			r.Code = uint32(codes.InvalidArgument)
			return r
		}
		// 把平台请求转换为数据库过滤条件，查询结果再逐条编码成协议消息。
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
				// 旧状态记录缺少网关标识时，用当前网关标识补齐。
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
	// 把查询错误写入本次响应，业务查询失败后仍可继续使用这条流。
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
