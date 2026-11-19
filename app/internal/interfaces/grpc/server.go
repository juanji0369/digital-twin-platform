package grpcapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/connectivity"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type ReadConfiguration func(context.Context, string, uint64) (domain.Delta, error)

type RecordDiagnostic func(context.Context, string, string, any) error

type Server struct {
	pb.UnimplementedGatewayServiceServer
	sessions   *connectivity.Service
	readConfig ReadConfiguration
	receiver   *monitoring.Receiver
	record     RecordDiagnostic
	timeout    time.Duration
}

func New(sessions *connectivity.Service, readConfig ReadConfiguration, receiver *monitoring.Receiver, record RecordDiagnostic, timeout time.Duration) *Server {
	return &Server{sessions: sessions, readConfig: readConfig, receiver: receiver, record: record, timeout: timeout}
}

func (s *Server) Connect(raw grpc.BidiStreamingServer[pb.GatewayMessage, pb.AppMessage]) error {
	ctx := raw.Context()
	md, _ := metadata.FromIncomingContext(ctx)
	ids, tokens := md.Get("gateway-id"), md.Get("gateway-token")
	if len(ids) != 1 || len(tokens) != 1 {
		return status.Error(codes.Unauthenticated, "需要网关凭据")
	}
	id := ids[0]
	if !s.sessions.Authenticate(id, tokens[0]) {
		return status.Error(codes.Unauthenticated, "网关凭据无效")
	}
	if err := raw.SendHeader(metadata.MD{}); err != nil {
		return err
	}
	link := &gatewayLink{Stream: wire.New[*pb.AppMessage, *pb.GatewayMessage](ctx, raw.Send), gatewayID: id}
	defer link.Close()
	session, err := s.sessions.Attach(id, tokens[0], link)
	if err != nil {
		return status.Error(codes.Unauthenticated, "网关凭据无效")
	}
	defer s.sessions.Detach(session)
	requests := make(chan *pb.GatewayMessage, 8)
	errs := make(chan error, 2)
	go func() {
		defer close(requests)
		for {
			m, err := raw.Recv()
			if err != nil {
				if err != io.EOF {
					errs <- err
				}
				return
			}
			if m.GetRequestId() == "" {
				errs <- status.Error(codes.InvalidArgument, "缺少 requestId")
				return
			}
			switch m.Body.(type) {
			case *pb.GatewayMessage_ConfigReq, *pb.GatewayMessage_ReportReq, *pb.GatewayMessage_StatusReportReq:
				// 响应必须继续匹配在途请求，业务积压时不能阻塞接收循环。
				select {
				case <-link.Context().Done():
					return
				case requests <- m:
				default:
					errs <- status.Error(codes.ResourceExhausted, "网关业务请求积压")
					return
				}
			default:
				link.Resolve(m)
			}
		}
	}()
	go func() {
		// 单个会话按接收顺序执行配置查询及上报。
		ctx := link.Context()
		for {
			select {
			case <-ctx.Done():
				return
			case m, open := <-requests:
				if !open {
					errs <- nil
					return
				}
				if ctx.Err() != nil {
					return
				}
				if err := s.dispatch(link, session, m); err != nil {
					errs <- err
					return
				}
			}
		}
	}()
	select {
	case <-link.Context().Done():
		return nil
	case err := <-errs:
		return err
	}
}

func (s *Server) dispatch(link *gatewayLink, session *connectivity.Session, m *pb.GatewayMessage) error {
	ctx := link.Context()
	id := link.gatewayID
	out := &pb.AppMessage{RequestId: m.RequestId}
	switch body := m.Body.(type) {
	case *pb.GatewayMessage_ConfigReq:
		if body.ConfigReq.GetGatewayId() != id {
			return status.Error(codes.PermissionDenied, "网关归属错误")
		}
		delta, err := s.readConfig(ctx, id, body.ConfigReq.GetVersion())
		if err != nil {
			out.Code = uint32(codes.Internal)
			out.Message = "读取发布配置失败"
		} else {
			if delta.BaseVersion > delta.Version {
				s.local(id, "app.error", map[string]any{"operation": "config.sync", "reason": "gateway_version_ahead"})
			}
			out.Body = &pb.AppMessage_ConfigResp{ConfigResp: configResponse(delta)}
		}
	case *pb.GatewayMessage_ReportReq:
		r := body.ReportReq
		if r.GetGatewayId() != id {
			return status.Error(codes.PermissionDenied, "网关归属错误")
		}
		items := make([]model.Sample, 0, len(r.Records))
		for _, sample := range r.Records {
			items = append(items, wire.SampleModel(sample))
		}
		s.receiver.Records(ctx, session.View(), session.ID(), r.BatchId, r.Timestamp, items)
		return nil
	case *pb.GatewayMessage_StatusReportReq:
		r := body.StatusReportReq
		if r.GetGatewayId() != id {
			return status.Error(codes.PermissionDenied, "网关归属错误")
		}
		snapshot := model.Snapshot{Timestamp: r.Timestamp, Version: r.Version, Status: wire.RuntimeModel(r.GetStatus())}
		switch err := s.receiver.Snapshot(ctx, session.View(), session.ID(), snapshot); {
		case errors.Is(err, monitoring.ErrInvalidSnapshot):
			out.Code = uint32(codes.InvalidArgument)
			out.Message = err.Error()
		case err != nil:
			out.Code = uint32(codes.Internal)
			out.Message = "状态事件写入失败"
			slog.Error("状态事件写入失败", "gateway", id, "error", err)
		default:
			out.Body = &pb.AppMessage_ReportResp{ReportResp: &pb.ReportResp{Timestamp: model.Now()}}
		}
	}
	reply, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	return link.Send(reply, out)
}

func (s *Server) local(id, kind string, details any) {
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	defer cancel()
	if err := s.record(ctx, kind, id, details); err != nil {
		slog.Error("业务事件写入失败", "gateway", id, "error", err)
	}
}
