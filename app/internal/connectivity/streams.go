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
	Status   Method = "SyncStatus"
	Samples  Method = "ReportSamples"
	History  Method = "QueryHistory"
	Logs     Method = "AccessLogFiles"
	Versions Method = "WatchConfigVersion"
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
	Body    any
	Context context.Context
	replies chan Reply
}
type Reply struct {
	Body any
	Code uint32
}

func (s *Service) OpenStream(ctx context.Context, id, token string, method Method) (*Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.authenticated(id, token) {
		return nil, ErrInvalidCredentials
	}
	key := streamKey{id, method}
	// 按网关和业务类型替换旧流。采集流重连时，历史查询流仍可继续处理请求。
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
func (s *Service) Proxy(ctx context.Context, id string, method Method, body any, consume func(any) (bool, error)) (err error) {
	s.mu.Lock()
	st := s.streams[streamKey{id, method}]
	s.mu.Unlock()
	if st == nil {
		return ErrGatewayOffline
	}
	// 发送请求和等待全部回复共用一个超时期限。
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	req := ProxyRequest{ID: model.ID(), Body: body, Context: ctx, replies: make(chan Reply)}
	trace := traceRequest(req)
	s.Record("gRPC."+trace.message+"Req", id, trace.device, trace.request)
	// 请求结束时记录一次最终响应。下载写入累计字节数，超时另外记录网关超时事件。
	defer func() {
		code := ErrorCode(err)
		trace.result["code"] = code.String()
		if trace.message == "LogFile" {
			trace.result["size"] = trace.bytes
			trace.result["fileName"] = trace.file
		}
		s.Record("gRPC."+trace.message+"Resp", id, trace.device, trace.result)
		if code == codes.DeadlineExceeded {
			s.Record("runtime.gatewayTimeout", id, trace.device, map[string]any{"requestId": req.ID, "messageType": trace.message + "Req", "timeoutMs": s.timeout.Milliseconds()})
		}
	}()

	st.mu.Lock()
	// 先用请求 ID 登记回复通道。即使网关立即返回，也能找到正在等待的请求。
	st.pending[req.ID] = &req
	st.mu.Unlock()
	// 成功、取消或超时都会清理等待表，避免迟来的回复再占用资源。
	defer func() { st.mu.Lock(); delete(st.pending, req.ID); st.mu.Unlock() }()
	select {
	case <-st.Context.Done():
		return ErrGatewayOffline
	case <-ctx.Done():
		return status.FromContextError(ctx.Err()).Err()
	case st.Requests <- req:
	}
	for {
		select {
		case <-st.Context.Done():
			return ErrGatewayOffline
		case <-ctx.Done():
			return status.FromContextError(ctx.Err()).Err()
		case r := <-req.replies:
			if r.Code != 0 {
				return status.Error(codes.Code(r.Code), "网关查询失败")
			}
			trace.received(r.Body)
			// 历史查询收到一页就结束，日志下载需要继续接收数据块，由调用方判断何时收完。
			done, err := consume(r.Body)
			if err != nil || done {
				return err
			}
		}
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

func (s *Service) Runtime(ctx context.Context, id string) (*pb.StatusResp, error) {
	var out *pb.StatusResp
	err := s.Proxy(ctx, id, Status, &pb.StatusReq{Timestamp: model.Now()}, func(body any) (bool, error) {
		// 平台查询的是目标网关当前的完整状态，回复类型和网关身份都必须匹配。
		resp, ok := body.(*pb.StatusResp)
		if !ok || resp == nil || resp.GatewayId != id {
			return true, io.ErrUnexpectedEOF
		}
		out = resp
		return true, nil
	})
	return out, err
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
