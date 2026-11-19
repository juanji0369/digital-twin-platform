package connectivity

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"io"
	"log/slog"
	"sync"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type ReadConfiguration func(context.Context, string) (domain.View, domain.Index, error)

type Auditing interface {
	Snapshot(context.Context, string, model.Snapshot) error
	Local(context.Context, string, string, any) error
}
type Stream = wire.Stream[*pb.AppMessage, *pb.GatewayMessage]
type peer struct {
	stream  *Stream
	id      string
	notify  chan struct{}
	version uint64
}

type Server struct {
	pb.UnimplementedGatewayServiceServer
	readConfig     ReadConfiguration
	audit          Auditing
	views          map[string]*monitoring.Gateway
	tokens         map[string][sha256.Size]byte
	timeout, retry time.Duration
	mu             sync.Mutex
	peers          map[string]*peer
}

func New(readConfig ReadConfiguration, audit Auditing, views map[string]*monitoring.Gateway, tokens map[string]string, timeout, retry time.Duration) *Server {
	digests := make(map[string][sha256.Size]byte, len(tokens))
	for id, token := range tokens {
		digests[id] = sha256.Sum256([]byte(token))
	}
	return &Server{readConfig: readConfig, audit: audit, views: views, tokens: digests, timeout: timeout, retry: retry, peers: map[string]*peer{}}
}

func (s *Server) View(id string) *monitoring.Gateway {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.views[id]
}

func (s *Server) Register(id string, view domain.View, digest [sha256.Size]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.views[id] = monitoring.New(id, view)
	s.tokens[id] = digest
}

func (s *Server) Version(id string) uint64 {
	if view := s.View(id); view != nil {
		return view.Status().Version
	}
	return 0
}

func (s *Server) ApplyConfiguration(id string, view domain.View, newVersion bool) {
	s.View(id).SetConfig(view)
	if newVersion {
		s.Notify(id, view.Version)
	}
}

func (s *Server) Rotate(id string, digest [sha256.Size]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[id] = digest
	// 轮换立即断开旧会话，网关使用新凭据重新接入。
	s.disconnect(id)
}

// Remove 撤销凭据并关闭当前会话。
func (s *Server) Remove(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disconnect(id)
	delete(s.tokens, id)
	delete(s.views, id)
}

// disconnect 由持有 s.mu 的调用方执行。
func (s *Server) disconnect(id string) {
	if p := s.peers[id]; p != nil {
		p.stream.Close()
		delete(s.peers, id)
		s.views[id].Connection(p.id, "offline")
	}
}

func (s *Server) Notify(id string, version uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.peers[id]; p != nil && p.version < version {
		p.version = version
		select {
		case p.notify <- struct{}{}:
		default:
		}
	}
}

func (s *Server) Call(ctx context.Context, id string, m *pb.AppMessage) (*pb.GatewayMessage, error) {
	s.mu.Lock()
	p := s.peers[id]
	s.mu.Unlock()
	if p == nil {
		return nil, status.Error(codes.Unavailable, "网关离线")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	return p.stream.Call(ctx, m)
}

func (s *Server) Connect(raw grpc.BidiStreamingServer[pb.GatewayMessage, pb.AppMessage]) error {
	ctx := raw.Context()
	md, _ := metadata.FromIncomingContext(ctx)
	ids, tokens := md.Get("gateway-id"), md.Get("gateway-token")
	if len(ids) != 1 || len(tokens) != 1 {
		return status.Error(codes.Unauthenticated, "需要网关凭据")
	}
	id := ids[0]
	s.mu.Lock()
	want, exists := s.tokens[id]
	s.mu.Unlock()
	got := sha256.Sum256([]byte(tokens[0]))
	if !exists || subtle.ConstantTimeCompare(want[:], got[:]) != 1 {
		return status.Error(codes.Unauthenticated, "网关凭据无效")
	}
	if err := raw.SendHeader(metadata.MD{}); err != nil {
		return err
	}
	p := &peer{stream: wire.New[*pb.AppMessage, *pb.GatewayMessage](ctx, raw.Send), id: model.ID(), notify: make(chan struct{}, 1)}
	s.mu.Lock()
	// 发送响应头期间可能轮换凭据或删除网关，注册业务流前再次检查。
	if current, exists := s.tokens[id]; !exists || current != want {
		s.mu.Unlock()
		p.stream.Close()
		return status.Error(codes.Unauthenticated, "网关凭据无效")
	}
	view := s.views[id]
	old := s.peers[id]
	s.peers[id] = p
	view.Connection(p.id, "online")
	s.mu.Unlock()
	if old != nil {
		old.stream.Close()
	}
	defer func() {
		p.stream.Close()
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.peers[id] == p {
			delete(s.peers, id)
			view.Connection(p.id, "offline")
		}
	}()
	go s.sendVersions(id, p)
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
				case <-p.stream.Context().Done():
					return
				case requests <- m:
				default:
					errs <- status.Error(codes.ResourceExhausted, "网关业务请求积压")
					return
				}
			default:
				p.stream.Resolve(m)
			}
		}
	}()
	go func() {
		// 单个会话按接收顺序执行配置查询及上报。
		ctx := p.stream.Context()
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
				if err := s.dispatch(p, id, view, m); err != nil {
					errs <- err
					return
				}
			}
		}
	}()
	select {
	case <-p.stream.Context().Done():
		return nil
	case err := <-errs:
		return err
	}
}

func (s *Server) dispatch(p *peer, id string, view *monitoring.Gateway, m *pb.GatewayMessage) error {
	ctx := p.stream.Context()
	out := &pb.AppMessage{RequestId: m.RequestId}
	switch body := m.Body.(type) {
	case *pb.GatewayMessage_ConfigReq:
		if body.ConfigReq.GetGatewayId() != id {
			return status.Error(codes.PermissionDenied, "网关归属错误")
		}
		view, index, err := s.readConfig(ctx, id)
		if err != nil {
			out.Code = uint32(codes.Internal)
			out.Message = "读取发布配置失败"
		} else {
			if body.ConfigReq.Version > view.Version {
				s.local(id, "app.error", map[string]any{"operation": "config.sync", "reason": "gateway_version_ahead"})
			}
			out.Body = &pb.AppMessage_ConfigResp{ConfigResp: ConfigResponse(body.ConfigReq.Version, view, index)}
		}
	case *pb.GatewayMessage_ReportReq:
		r := body.ReportReq
		if r.GetGatewayId() != id {
			return status.Error(codes.PermissionDenied, "网关归属错误")
		}
		items := make([]model.Sample, 0, len(r.Records))
		valid := r.Timestamp > 0 && r.BatchId != "" && len(r.Records) > 0
		seen := map[model.Key]bool{}
		for _, sample := range r.Records {
			v := wire.SampleModel(sample)
			if seen[v.Key()] || !v.Valid() {
				valid = false
				break
			}
			seen[v.Key()] = true
			items = append(items, v)
		}
		if valid {
			view.Records(p.id, r.Timestamp, items)
		} else {
			s.local(id, "app.error", map[string]string{"operation": "collection.report", "reason": "invalid_batch"})
		}
		return nil
	case *pb.GatewayMessage_StatusReportReq:
		r := body.StatusReportReq
		if r.GetGatewayId() != id {
			return status.Error(codes.PermissionDenied, "网关归属错误")
		}
		runtime, err := wire.RuntimeModel(r.GetStatus())
		if err != nil || r.Timestamp == 0 {
			out.Code = uint32(codes.InvalidArgument)
			out.Message = "状态快照非法"
			break
		}
		snapshot := model.Snapshot{Timestamp: r.Timestamp, Version: r.Version, Status: runtime}
		if err = s.audit.Snapshot(ctx, id, snapshot); err != nil {
			out.Code = uint32(codes.Internal)
			out.Message = "状态事件写入失败"
			slog.Error("状态事件写入失败", "gateway", id, "error", err)
		} else {
			view.Runtime(p.id, snapshot)
			out.Body = &pb.AppMessage_ReportResp{ReportResp: &pb.ReportResp{Timestamp: model.Now()}}
		}
	}
	reply, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	return p.stream.Send(reply, out)
}

func (s *Server) sendVersions(id string, p *peer) {
	for {
		select {
		case <-p.stream.Context().Done():
			return
		case <-p.notify:
		}
		for p.stream.Context().Err() == nil {
			s.mu.Lock()
			version := p.version
			s.mu.Unlock()
			ctx, cancel := context.WithTimeout(p.stream.Context(), s.timeout)
			response, err := p.stream.Call(ctx, &pb.AppMessage{RequestId: model.ID(), Body: &pb.AppMessage_ConfigVersionReq{
				ConfigVersionReq: &pb.ConfigVersionReq{GatewayId: id, Timestamp: model.Now(), Version: version}}})
			cancel()
			s.mu.Lock()
			latest := p.version
			s.mu.Unlock()
			if err == nil && response.GetConfigVersionResp() != nil && latest == version {
				break
			}
			if latest != version {
				continue
			}
			timer := time.NewTimer(s.retry)
			select {
			case <-p.stream.Context().Done():
				timer.Stop()
				return
			case <-p.notify:
				timer.Stop()
			case <-timer.C:
			}
		}
	}
}

func (s *Server) local(id, kind string, details any) {
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	defer cancel()
	if err := s.audit.Local(ctx, kind, id, details); err != nil {
		slog.Error("业务事件写入失败", "gateway", id, "error", err)
	}
}
