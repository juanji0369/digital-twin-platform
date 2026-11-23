package grpcapi

import (
	"context"
	"errors"
	"io"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/connectivity"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/monitoring/domain"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

func identity(ctx context.Context) (string, string, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	ids, tokens := md.Get("gateway-id"), md.Get("gateway-token")
	if len(ids) != 1 || len(tokens) != 1 {
		return "", "", status.Error(codes.Unauthenticated, "需要网关凭据")
	}
	return ids[0], tokens[0], nil
}
func (s *Server) open(raw grpc.ServerStream, method connectivity.Method) (*connectivity.Stream, error) {
	id, token, err := identity(raw.Context())
	if err != nil {
		return nil, err
	}
	st, err := s.sessions.OpenStream(raw.Context(), id, token, method)
	if err != nil {
		return nil, status.Error(codes.Unauthenticated, "网关凭据无效")
	}
	if err = raw.SendHeader(metadata.MD{}); err != nil {
		s.sessions.CloseStream(st)
		return nil, err
	}
	return st, nil
}
func (s *Server) GetConfigDelta(ctx context.Context, in *pb.ConfigReq) (*pb.ConfigResp, error) {
	id, token, err := identity(ctx)
	if err != nil {
		return nil, err
	}
	if !s.sessions.Authenticate(id, token) {
		return nil, status.Error(codes.Unauthenticated, "网关凭据无效")
	}
	if in.GatewayId != id {
		return nil, status.Error(codes.PermissionDenied, "网关归属错误")
	}
	if in.Timestamp == 0 {
		return nil, status.Error(codes.InvalidArgument, "缺少请求时间")
	}
	delta, err := s.readConfig(ctx, id, in.Version)
	if err != nil {
		return nil, status.Error(codes.Internal, "读取配置失败")
	}
	return configResponse(delta), nil
}
func (s *Server) WatchConfigVersion(_ *emptypb.Empty, raw grpc.ServerStreamingServer[pb.ConfigVersionNotification]) error {
	st, err := s.open(raw, connectivity.Versions)
	if err != nil {
		return err
	}
	defer s.sessions.CloseStream(st)
	return serveStream(st, func() error {
		for {
			select {
			case <-st.Context.Done():
				return st.Context.Err()
			case v := <-st.Notifications:
				if err := raw.Send(&pb.ConfigVersionNotification{Timestamp: model.Now(), Version: v}); err != nil {
					return err
				}
			}
		}
	})
}

// 替换或撤销流时让 RPC handler 退出，解除底层阻塞的 Recv/Send。
func serveStream(st *connectivity.Stream, workers ...func() error) error {
	errs := make(chan error, len(workers))
	for _, work := range workers {
		go func() { errs <- work() }()
	}
	select {
	case <-st.Context.Done():
		return status.Error(codes.Canceled, "流已结束")
	case err := <-errs:
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
}
func (s *Server) ReportSamples(raw grpc.ClientStreamingServer[pb.CollectionReportReq, emptypb.Empty]) error {
	st, err := s.open(raw, connectivity.Samples)
	if err != nil {
		return err
	}
	defer s.sessions.CloseStream(st)
	return serveStream(st, func() error {
		for {
			r, err := raw.Recv()
			if errors.Is(err, io.EOF) {
				return raw.SendAndClose(&emptypb.Empty{})
			}
			if err != nil {
				return err
			}
			items := make([]model.Sample, 0, len(r.Samples))
			for _, p := range r.Samples {
				item := model.Sample{DeviceID: p.GetDeviceId(), PropertyID: p.GetPropertyId(), Timestamp: r.Timestamp}
				switch v := p.GetResult().(type) {
				case *pb.ReportSample_Code:
					item.Code = v.Code
				case *pb.ReportSample_Value:
					n := float64(v.Value)
					item.Value = &n
				case *pb.ReportSample_ValueFloat64:
					item.TransformType = "float64"
					item.Value = &v.ValueFloat64
				}
				items = append(items, item)
			}
			if !domain.ValidBatch(st.Gateway, r.Timestamp, items) {
				return status.Error(codes.InvalidArgument, "采集批次非法")
			}
			if st.Context.Err() == nil {
				st.View.ReportBatch(st.Context, r.Version, r.Timestamp, items)
			}
		}
	})
}
func (s *Server) SyncStatus(raw grpc.BidiStreamingServer[pb.GatewayStatusMessage, pb.AppStatusMessage]) error {
	st, err := s.open(raw, connectivity.Status)
	if err != nil {
		return err
	}
	defer s.sessions.CloseStream(st)
	return serveStream(st, func() error {
		for {
			m, err := raw.Recv()
			if err != nil {
				return err
			}
			if r := m.GetStatusReportReq(); r != nil {
				if r.GatewayId != st.Gateway {
					return status.Error(codes.PermissionDenied, "网关归属错误")
				}
				snapshot := model.Snapshot{Timestamp: r.Timestamp, Version: r.Version, Status: wire.RuntimeModel(r.Status)}
				if st.Context.Err() != nil {
					return st.Context.Err()
				}
				if err = s.receiver.Snapshot(st.Context, st.View, st.ID, snapshot); err != nil {
					return err
				}
			} else {
				st.Reply(m.RequestId, connectivity.Reply{Body: m.GetStatusResp(), Code: m.Code})
			}
		}
	}, func() error {
		return sendRequests(st, func(req connectivity.ProxyRequest) error {
			return raw.Send(&pb.AppStatusMessage{RequestId: req.ID, StatusReq: req.Body.(*pb.StatusReq)})
		})
	})
}
func sendRequests(st *connectivity.Stream, send func(connectivity.ProxyRequest) error) error {
	for {
		select {
		case <-st.Context.Done():
			return st.Context.Err()
		case req := <-st.Requests:
			if req.Context.Err() == nil {
				if err := send(req); err != nil {
					return err
				}
			}
		}
	}
}
func (s *Server) QueryHistory(raw grpc.BidiStreamingServer[pb.GatewayHistoryMessage, pb.AppHistoryMessage]) error {
	st, err := s.open(raw, connectivity.History)
	if err != nil {
		return err
	}
	defer s.sessions.CloseStream(st)
	return serveStream(st, func() error {
		for {
			m, err := raw.Recv()
			if err != nil {
				return err
			}
			st.Reply(m.RequestId, connectivity.Reply{Body: m, Code: m.Code})
		}
	}, func() error {
		return sendRequests(st, func(req connectivity.ProxyRequest) error {
			m := req.Body.(*pb.AppHistoryMessage)
			m.RequestId = req.ID
			return raw.Send(m)
		})
	})
}
func (s *Server) AccessLogFiles(raw grpc.BidiStreamingServer[pb.GatewayLogMessage, pb.AppLogMessage]) error {
	st, err := s.open(raw, connectivity.Logs)
	if err != nil {
		return err
	}
	defer s.sessions.CloseStream(st)
	return serveStream(st, func() error {
		for {
			m, err := raw.Recv()
			if err != nil {
				return err
			}
			st.Reply(m.RequestId, connectivity.Reply{Body: m, Code: m.Code})
		}
	}, func() error {
		return sendRequests(st, func(req connectivity.ProxyRequest) error {
			m := req.Body.(*pb.AppLogMessage)
			m.RequestId = req.ID
			return raw.Send(m)
		})
	})
}
