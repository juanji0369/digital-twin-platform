package grpcapi

import (
	"context"
	"errors"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
)

type gatewayLink struct {
	*wire.Stream[*pb.AppMessage, *pb.GatewayMessage]
	gatewayID string
}

func (l *gatewayLink) NotifyVersion(ctx context.Context, version uint64) error {
	response, err := l.Call(ctx, &pb.AppMessage{RequestId: model.ID(), Body: &pb.AppMessage_ConfigVersionReq{
		ConfigVersionReq: &pb.ConfigVersionReq{GatewayId: l.gatewayID, Timestamp: model.Now(), Version: version},
	}})
	if err == nil && response.GetConfigVersionResp() == nil {
		return errors.New("配置通知响应缺少数据")
	}
	return err
}

func (l *gatewayLink) History(ctx context.Context, f records.Filter) (records.Page[records.HistoryRecord], error) {
	response, err := l.Call(ctx, &pb.AppMessage{RequestId: model.ID(), Body: &pb.AppMessage_HistoryReq{
		HistoryReq: &pb.HistoryReq{DeviceId: f.Device, PropertyIds: f.Properties, From: f.From, To: f.To, PageSize: f.Size, Page: f.Page, Timestamp: model.Now()}}})
	if err != nil {
		return records.Page[records.HistoryRecord]{}, err
	}
	h := response.GetHistoryResp()
	if h == nil {
		return records.Page[records.HistoryRecord]{}, errors.New("历史响应缺少数据")
	}
	page := records.Page[records.HistoryRecord]{Data: []records.HistoryRecord{}, Page: h.Page, Size: h.PageSize, Total: h.Total}
	for _, r := range h.List {
		page.Data = append(page.Data, records.HistoryRecord{Sample: wire.SampleModel(r)})
	}
	return page, nil
}

func (l *gatewayLink) StatusHistory(ctx context.Context, f records.Filter) (records.Page[records.StatusRecord], error) {
	response, err := l.Call(ctx, &pb.AppMessage{RequestId: model.ID(), Body: &pb.AppMessage_StatusHistoryReq{
		StatusHistoryReq: &pb.StatusHistoryReq{From: f.From, To: f.To, PageSize: f.Size, Page: f.Page, Timestamp: model.Now()}}})
	if err != nil {
		return records.Page[records.StatusRecord]{}, err
	}
	h := response.GetStatusHistoryResp()
	if h == nil {
		return records.Page[records.StatusRecord]{}, errors.New("状态历史响应缺少数据")
	}
	page := records.Page[records.StatusRecord]{Data: []records.StatusRecord{}, Page: h.Page, Size: h.PageSize, Total: h.Total}
	for _, r := range h.List {
		item := records.SnapshotRecord(r.GatewayId, model.Snapshot{Timestamp: r.Timestamp, Version: r.Version, Status: wire.RuntimeModel(r.Status)})
		page.Data = append(page.Data, item)
	}
	return page, nil
}
