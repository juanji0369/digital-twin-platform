package connectivity

import (
	"context"
	"io"
	"sync"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/gatewayview"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Method string

const (
	Status              Method = "SyncStatus"
	Samples             Method = "ReportSamples"
	HistoricalSamples   Method = "ReportHistoricalSamples"
	PrioritySamples     Method = "ReportPrioritySamples"
	Snapshots           Method = "ReportStatusSnapshots"
	HistoricalSnapshots Method = "ReportHistoricalStatusSnapshots"
	Diagnostics         Method = "ReportDiagnosticLogs"
	Versions            Method = "WatchConfigVersion"
)

type streamKey struct {
	gateway string
	method  Method
}

type Stream struct {
	ID           string
	Gateway      string
	View         *gatewayview.Gateway
	Context      context.Context
	cancel       context.CancelFunc
	key          streamKey
	versionReady chan struct{}
	versions     []uint64
	Requests     chan ProxyRequest
	mu           sync.Mutex
	pending      map[string]*ProxyRequest
}
type ProxyRequest struct {
	ID      string
	Body    *pb.StatusReq
	Context context.Context
	replies chan Reply
}
type Reply struct {
	Body *pb.StatusResp
	Code uint32
}

func (s *Service) OpenStream(ctx context.Context, id, token string, method Method) (*Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.authenticated(id, token) {
		return nil, ErrInvalidCredentials
	}
	key := streamKey{id, method}
	// 按网关和业务类型替换旧流。采集流重连时，状态查询仍可继续处理请求。
	if previous := s.streams[key]; previous != nil {
		previous.cancel()
	}
	child, cancel := context.WithCancel(ctx)
	st := &Stream{ID: model.ID(), Gateway: id, View: s.views[id], Context: child, cancel: cancel, key: key, Requests: make(chan ProxyRequest), pending: make(map[string]*ProxyRequest)}
	if method == Versions {
		st.versionReady = make(chan struct{}, 1)
	}
	s.streams[key] = st
	// 大屏的在线状态由状态流决定，其他业务流可独立重连。
	if method == Status {
		s.Events.Sessions.Publish(gatewayview.SessionChange{Gateway: st.View, Session: st.ID, State: "online"})
	}
	return st, nil
}
func (s *Service) CloseStream(st *Stream) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st.cancel()
	// 旧流可能在新流接通后才退出。核对流实例，防止旧流注销新连接。
	if s.streams[st.key] != st {
		return
	}
	delete(s.streams, st.key)
	if st.key.method == Status {
		s.Events.Sessions.Publish(gatewayview.SessionChange{Gateway: st.View, Session: st.ID, State: "offline"})
	}
}
func (s *Service) Runtime(ctx context.Context, id string) (out *pb.StatusResp, err error) {
	s.mu.Lock()
	st := s.streams[streamKey{id, Status}]
	s.mu.Unlock()
	if st == nil {
		return nil, ErrGatewayOffline
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	req := ProxyRequest{ID: model.ID(), Context: ctx, Body: &pb.StatusReq{Timestamp: model.Now()}, replies: make(chan Reply)}
	s.Record("gRPC.StatusReq", id, "", map[string]any{"requestId": req.ID})
	defer func() {
		code := ErrorCode(err)
		details := map[string]any{"requestId": req.ID, "code": code.String()}
		if out != nil {
			details["version"] = out.Version
		}
		s.Record("gRPC.StatusResp", id, "", details)
		if code == codes.DeadlineExceeded {
			s.Record("runtime.gatewayTimeout", id, "", map[string]any{"requestId": req.ID, "messageType": "StatusReq", "timeoutMs": s.timeout.Milliseconds()})
		}
	}()
	st.mu.Lock()
	st.pending[req.ID] = &req
	st.mu.Unlock()
	defer func() { st.mu.Lock(); delete(st.pending, req.ID); st.mu.Unlock() }()
	select {
	case <-st.Context.Done():
		return nil, ErrGatewayOffline
	case <-ctx.Done():
		return nil, status.FromContextError(ctx.Err()).Err()
	case st.Requests <- req:
	}
	select {
	case <-st.Context.Done():
		return nil, ErrGatewayOffline
	case <-ctx.Done():
		return nil, status.FromContextError(ctx.Err()).Err()
	case r := <-req.replies:
		if r.Code != 0 {
			return nil, status.Error(codes.Code(r.Code), "网关查询失败")
		}
		if r.Body == nil || r.Body.GatewayId != id {
			return nil, io.ErrUnexpectedEOF
		}
		return r.Body, nil
	}
}
func (st *Stream) Reply(id string, r Reply) {
	st.mu.Lock()
	req := st.pending[id]
	st.mu.Unlock()
	// 找不到等待方说明请求已经结束。投递时也监听请求和流的取消，避免阻塞接收协程。
	if req == nil {
		return
	}
	select {
	case <-req.Context.Done():
	case <-st.Context.Done():
	case req.replies <- r:
	}
}

// 每次发布都保留版本号。通知流在锁外发送，慢网关不会阻塞下一笔配置事务。
func (st *Stream) queueVersion(v uint64) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.versions = append(st.versions, v)
	select {
	case st.versionReady <- struct{}{}:
	default:
	}
}
func (st *Stream) NextVersions() ([]uint64, error) {
	select {
	case <-st.Context.Done():
		return nil, st.Context.Err()
	case <-st.versionReady:
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	versions := st.versions
	st.versions = nil
	return versions, nil
}
