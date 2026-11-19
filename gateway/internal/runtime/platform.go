package runtime

import (
	"context"
	"errors"
	"log/slog"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type stream = wire.Stream[*pb.GatewayMessage, *pb.AppMessage]

func (g *Gateway) currentStream() *stream {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stream
}

func (g *Gateway) platform(ctx context.Context, client pb.GatewayServiceClient, token string) {
	for ctx.Err() == nil {
		if err := g.connect(ctx, client, token); err != nil && ctx.Err() == nil {
			slog.Warn("平台流结束", "gateway", g.id, "error", err)
		}
		timer := time.NewTimer(g.retry)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

type syncRequest struct {
	version  uint64
	cancel   context.CancelFunc
	applying bool
}

type syncSignal struct{ wake chan struct{} }

func (g *Gateway) connect(ctx context.Context, client pb.GatewayServiceClient, token string) error {
	ctx, cancel := context.WithCancel(metadata.AppendToOutgoingContext(ctx, "gateway-id", g.id, "gateway-token", token))
	defer cancel()
	raw, err := client.Connect(ctx)
	if err != nil {
		return err
	}
	// gRPC 初始头部在 App 验证身份后发送，之后才把业务流标记为就绪。
	if _, err = raw.Header(); err != nil {
		return err
	}
	s := wire.New[*pb.GatewayMessage, *pb.AppMessage](ctx, raw.Send)
	updates := &syncSignal{wake: make(chan struct{}, 1)}
	g.mu.Lock()
	g.stream = s
	g.syncVersion = 0
	g.mu.Unlock()
	defer func() {
		s.Close()
		g.mu.Lock()
		if g.stream == s {
			g.stream = nil
		}
		g.mu.Unlock()
	}()
	go func() { <-s.Context().Done(); cancel() }()
	done := make(chan struct{})
	go func() { defer close(done); g.sync(s, updates) }()
	defer func() { s.Close(); <-done }()
	g.streamReady()
	queries := make(chan struct{}, 8)
	for {
		m, err := raw.Recv()
		if err != nil {
			return err
		}
		switch body := m.Body.(type) {
		case *pb.AppMessage_ConfigVersionReq:
			response := &pb.GatewayMessage{RequestId: m.RequestId}
			if m.RequestId == "" || body.ConfigVersionReq.GetGatewayId() != g.id || body.ConfigVersionReq.GetTimestamp() == 0 {
				response.Code = uint32(codes.InvalidArgument)
				response.Message = "版本通知非法"
			} else {
				g.notice(updates, body.ConfigVersionReq.Version)
				response.Body = &pb.GatewayMessage_ConfigVersionResp{ConfigVersionResp: &pb.ConfigVersionResp{Timestamp: model.Now()}}
			}
			g.reply(s, response)
		case *pb.AppMessage_StatusReq:
			snapshot := g.snapshot()
			g.reply(s, &pb.GatewayMessage{RequestId: m.RequestId, Body: &pb.GatewayMessage_StatusResp{StatusResp: &pb.StatusResp{
				GatewayId: g.id, Timestamp: snapshot.Timestamp, Version: snapshot.Version, Status: wire.Runtime(snapshot.Status)}}})
		case *pb.AppMessage_HistoryReq, *pb.AppMessage_StatusHistoryReq:
			select {
			case queries <- struct{}{}:
				g.queryWG.Go(func() {
					defer func() { <-queries }()
					g.handleQuery(s, m)
				})
			default:
				g.reply(s, &pb.GatewayMessage{RequestId: m.RequestId, Code: uint32(codes.ResourceExhausted), Message: "查询并发已满"})
			}
		default:
			s.Resolve(m)
		}
	}
}

func (g *Gateway) notice(updates *syncSignal, version uint64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if version <= g.syncVersion || version <= g.version && g.request == nil {
		return
	}
	g.syncVersion = version
	if req := g.request; req != nil && !req.applying && version > req.version {
		req.cancel()
	}
	select {
	case updates.wake <- struct{}{}:
	default:
	}
}

func (g *Gateway) sync(s *stream, u *syncSignal) {
	need := true
	for s.Context().Err() == nil {
		if !need {
			select {
			case <-s.Context().Done():
				return
			case <-u.wake:
			}
		}
		need = false
		g.mu.Lock()
		old, base, target := g.config, g.version, g.syncVersion
		reqCtx, cancel := context.WithTimeout(s.Context(), g.timeout)
		req := &syncRequest{version: target, cancel: cancel}
		g.request = req
		g.mu.Unlock()

		response, err := s.Call(reqCtx, &pb.GatewayMessage{RequestId: model.ID(), Body: &pb.GatewayMessage_ConfigReq{
			ConfigReq: &pb.ConfigReq{GatewayId: g.id, Timestamp: model.Now(), Version: base}}})
		cancel()
		if err == nil {
			result := response.GetConfigResp()
			if result == nil || result.BaseVersion != base || result.Timestamp == 0 {
				err = status.Error(codes.Internal, "配置响应缺少版本或时间")
			} else if result.Version != base {
				next, e := wire.ApplyConfig(old, base, result)
				if e == nil {
					var plans map[string]connectionPlan
					plans, e = prepare(next)
					if e == nil {
						g.mu.Lock()
						stale := g.syncVersion > req.version || g.closing || s.Context().Err() != nil
						if !stale {
							req.applying = true
						}
						g.mu.Unlock()
						if !stale {
							persist, stop := context.WithTimeout(g.life, g.timeout)
							e = g.saveConfig(persist, next, result.Version)
							stop()
							g.storageResult(true, "write", "CONFIG_WRITE_FAILED", e)
							if e == nil {
								g.apply(next, result.Version, plans)
							}
						}
					}
				}
				err = e
			}
		}
		g.mu.Lock()
		g.request = nil
		ahead := g.syncVersion > g.version
		newNotice := g.syncVersion > req.version
		select {
		case <-u.wake:
		default:
		}
		g.mu.Unlock()
		if newNotice {
			need = true
			continue
		}
		if err != nil && s.Context().Err() == nil {
			slog.Warn("配置同步失败", "gateway", g.id, "error", err)
		}
		if err != nil || ahead {
			need = true
			timer := time.NewTimer(g.retry)
			select {
			case <-s.Context().Done():
				timer.Stop()
				return
			case <-u.wake:
				timer.Stop()
			case <-timer.C:
			}
		}
	}
}

func (g *Gateway) reply(s *stream, r *pb.GatewayMessage) {
	ctx, cancel := context.WithTimeout(s.Context(), g.timeout)
	defer cancel()
	if err := s.Send(ctx, r); err != nil && s.Context().Err() == nil {
		slog.Warn("网关响应发送失败", "request", r.RequestId, "error", err)
	}
}

func (g *Gateway) handleQuery(s *stream, m *pb.AppMessage) {
	ctx, cancel := context.WithTimeout(s.Context(), g.timeout)
	defer cancel()
	r := &pb.GatewayMessage{RequestId: m.RequestId}
	var err error
	switch b := m.Body.(type) {
	case *pb.AppMessage_HistoryReq:
		q := b.HistoryReq
		f := records.Filter{Device: q.DeviceId, Properties: q.PropertyIds, From: q.From, To: q.To, Size: q.PageSize, Cursor: q.Cursor}
		var p records.Page[records.HistoryRecord]
		p, err = g.business.History(ctx, f)
		if !errors.Is(err, records.ErrFilter) && ctx.Err() == nil {
			g.storageResult(false, "history.read", "HISTORY_READ_FAILED", err)
		}
		if err == nil {
			out := &pb.HistoryResp{Timestamp: model.Now(), NextCursor: p.NextCursor}
			for _, row := range p.Data {
				out.Records = append(out.Records, &pb.HistoryRecord{RecordId: row.ID, Sample: wire.Sample(row.Sample), StoredAt: row.StoredAt})
			}
			r.Body = &pb.GatewayMessage_HistoryResp{HistoryResp: out}
		}
	case *pb.AppMessage_StatusHistoryReq:
		q := b.StatusHistoryReq
		var p records.Page[records.StatusRecord]
		p, err = g.business.StatusHistory(ctx, records.Filter{From: q.From, To: q.To, Size: q.PageSize, Cursor: q.Cursor})
		if !errors.Is(err, records.ErrFilter) && ctx.Err() == nil {
			g.storageResult(false, "status.read", "EVENT_READ_FAILED", err)
		}
		if err == nil {
			out := &pb.StatusHistoryResp{Timestamp: model.Now(), NextCursor: p.NextCursor}
			for _, row := range p.Data {
				item := &pb.StatusHistoryRecord{EventId: row.ID, GatewayId: g.id, OccurredAt: row.OccurredAt, Version: row.Version,
					RequestId: row.RequestID, CompletedAt: row.CompletedAt, Success: row.Success, FailureReason: row.FailureReason, StoredAt: row.StoredAt,
					StorageIssues: map[string]*pb.StorageState{}}
				for _, i := range row.Issues {
					item.ConnectionIssues = append(item.ConnectionIssues, wire.Issue(i))
				}
				for k, v := range row.Storage {
					item.StorageIssues[k] = wire.State(v)
				}
				out.Records = append(out.Records, item)
			}
			r.Body = &pb.GatewayMessage_StatusHistoryResp{StatusHistoryResp: out}
		}
	}
	if err != nil {
		switch {
		case errors.Is(err, records.ErrFilter):
			r.Code = uint32(codes.InvalidArgument)
			r.Message = err.Error()
		case ctx.Err() != nil:
			r.Code = uint32(status.FromContextError(ctx.Err()).Code())
			r.Message = "历史查询已取消或超时"
		default:
			r.Code = uint32(codes.Internal)
			r.Message = "本地历史查询失败"
		}
	}
	g.reply(s, r)
}
