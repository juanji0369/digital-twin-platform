package grpcapi

import (
	"context"
	"errors"
	"io"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/connectivity"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

func identity(ctx context.Context) (string, string, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	ids, tokens := md.Get("gateway-id"), md.Get("gateway-token")
	// 一个 RPC 只能绑定一组网关身份，缺少凭据或同时传入多组时拒绝处理。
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
	// 用响应头通知网关业务流已就绪。发送失败时撤销刚登记的流。
	if err = raw.SendHeader(metadata.MD{}); err != nil {
		s.sessions.CloseStream(st)
		return nil, err
	}
	s.sessions.Record("gRPC.Connect", id, "", map[string]any{"streamId": st.ID, "rpc": method})
	return st, nil
}
func (s *Server) GetConfigDelta(ctx context.Context, in *pb.ConfigReq) (out *pb.ConfigResp, err error) {
	id, token, err := identity(ctx)
	if err != nil {
		return nil, err
	}
	if !s.sessions.Authenticate(id, token) {
		return nil, status.Error(codes.Unauthenticated, "网关凭据无效")
	}
	s.sessions.Record("gRPC.ConfigReq", id, "", map[string]any{"version": in.Version})
	defer func() {
		details := map[string]any{"code": connectivity.ErrorCode(err).String()}
		if out != nil {
			details["baseVersion"] = out.BaseVersion
			details["version"] = out.Version
		}
		s.sessions.Record("gRPC.ConfigResp", id, "", details)
	}()
	// 用认证得到的网关 ID 核对请求，防止一个网关读取另一台的配置。
	if in.GatewayId != id {
		return nil, status.Error(codes.PermissionDenied, "网关归属错误")
	}
	if in.Timestamp == 0 {
		return nil, status.Error(codes.InvalidArgument, "缺少请求时间")
	}
	// 按请求里的本地版本计算配置差异，网关收到后再合并或替换本地配置。
	delta, err := s.readConfig(ctx, id, in.Version)
	if err != nil {
		return nil, status.Error(codes.Internal, "读取配置失败")
	}
	return configResponse(delta), nil
}
func (s *Server) WatchConfigVersion(_ *emptypb.Empty, raw grpc.ServerStreamingServer[pb.ConfigVersionNotification]) (err error) {
	st, err := s.open(raw, connectivity.Versions)
	if err != nil {
		return err
	}
	defer func() {
		s.sessions.CloseStream(st)
		s.sessions.Record("gRPC.Disconnect", st.Gateway, "", map[string]any{"streamId": st.ID, "rpc": connectivity.Versions, "code": connectivity.ErrorCode(err).String()})
	}()
	return serveStream(st, func() error {
		for {
			versions, err := st.NextVersions()
			if err != nil {
				return err
			}
			for _, v := range versions {
				// 推送发布版本号。网关收到后另行调用 GetConfigDelta 拉取配置。
				s.sessions.Record("gRPC.ConfigVersionNotification", st.Gateway, "", map[string]any{"version": v})
				if err := raw.Send(&pb.ConfigVersionNotification{Timestamp: model.Now(), Version: v}); err != nil {
					return err
				}
			}
		}
	})
}

func serveStream(st *connectivity.Stream, workers ...func() error) error {
	// 每个读写协程各有一个位置回传结果。流被替换或撤销时先结束 RPC，剩余协程也能退出。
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
func (s *Server) SyncStatus(raw grpc.BidiStreamingServer[pb.GatewayStatusMessage, pb.AppStatusMessage]) (err error) {
	st, err := s.open(raw, connectivity.Status)
	if err != nil {
		return err
	}
	defer func() {
		s.sessions.CloseStream(st)
		s.sessions.Record("gRPC.Disconnect", st.Gateway, "", map[string]any{"streamId": st.ID, "rpc": connectivity.Status, "code": connectivity.ErrorCode(err).String()})
	}()
	return serveStream(st, func() error {
		for {
			m, err := raw.Recv()
			if err != nil {
				return err
			}
			st.Reply(m.RequestId, connectivity.Reply{Body: m.GetStatusResp(), Code: m.Code})
		}
	}, func() error {
		return s.sendRequests(st, func(req connectivity.ProxyRequest) error {
			return raw.Send(&pb.AppStatusMessage{RequestId: req.ID, StatusReq: req.Body})
		})
	})
}
func (s *Server) sendRequests(st *connectivity.Stream, send func(connectivity.ProxyRequest) error) error {
	for {
		select {
		case <-st.Context.Done():
			return st.Context.Err()
		case req := <-st.Requests:
			// 请求排到发送时可能已经取消，只有仍有效的请求才发给网关。
			if req.Context.Err() == nil {
				if err := send(req); err != nil {
					s.sessions.Record("runtime.gatewaySendError", st.Gateway, "", map[string]any{"requestId": req.ID, "messageType": "StatusReq", "message": err.Error()})
					return err
				}
			}
		}
	}
}
