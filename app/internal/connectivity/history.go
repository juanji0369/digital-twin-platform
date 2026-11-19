package connectivity

import (
	"context"
	"errors"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
)

func (s *Server) History(ctx context.Context, id string, f records.Filter) (records.Page[records.HistoryRecord], error) {
	response, err := s.Call(ctx, id, &pb.AppMessage{RequestId: model.ID(), Body: &pb.AppMessage_HistoryReq{
		HistoryReq: &pb.HistoryReq{DeviceId: f.Device, PropertyIds: f.Properties, From: f.From, To: f.To, PageSize: f.Size, Cursor: f.Cursor, Timestamp: model.Now()}}})
	if err != nil {
		return records.Page[records.HistoryRecord]{}, err
	}
	h := response.GetHistoryResp()
	if h == nil {
		return records.Page[records.HistoryRecord]{}, errors.New("历史响应缺少数据")
	}
	page := records.Page[records.HistoryRecord]{Data: []records.HistoryRecord{}, NextCursor: h.NextCursor}
	for _, r := range h.Records {
		page.Data = append(page.Data, records.HistoryRecord{ID: r.RecordId, Sample: wire.SampleModel(r.Sample), StoredAt: r.StoredAt})
	}
	return page, nil
}

func (s *Server) StatusHistory(ctx context.Context, id string, f records.Filter) (records.Page[records.StatusRecord], error) {
	response, err := s.Call(ctx, id, &pb.AppMessage{RequestId: model.ID(), Body: &pb.AppMessage_StatusHistoryReq{
		StatusHistoryReq: &pb.StatusHistoryReq{From: f.From, To: f.To, PageSize: f.Size, Cursor: f.Cursor, Timestamp: model.Now()}}})
	if err != nil {
		return records.Page[records.StatusRecord]{}, err
	}
	h := response.GetStatusHistoryResp()
	if h == nil {
		return records.Page[records.StatusRecord]{}, errors.New("状态历史响应缺少数据")
	}
	page := records.Page[records.StatusRecord]{Data: []records.StatusRecord{}, NextCursor: h.NextCursor}
	for _, r := range h.Records {
		item := records.StatusRecord{ID: r.EventId, GatewayID: id, OccurredAt: r.OccurredAt, Version: r.Version, Issues: []model.Issue{},
			Storage: map[string]model.State{}, RequestID: r.RequestId, CompletedAt: r.CompletedAt, Success: r.Success, FailureReason: r.FailureReason, StoredAt: r.StoredAt}
		for _, i := range r.ConnectionIssues {
			item.Issues = append(item.Issues, wire.IssueModel(i))
		}
		for k, s := range r.StorageIssues {
			item.Storage[k] = wire.StateModel(s)
		}
		page.Data = append(page.Data, item)
	}
	return page, nil
}
