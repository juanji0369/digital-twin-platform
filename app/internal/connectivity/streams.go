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
	ID            string
	Gateway       string
	View          *gatewayview.Gateway
	Context       context.Context
	cancel        context.CancelFunc
	key           streamKey
	Notifications chan uint64
	Requests      chan ProxyRequest
	mu            sync.Mutex
	pending       map[string]*ProxyRequest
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
	if previous := s.streams[key]; previous != nil {
		previous.cancel()
	}
	child, cancel := context.WithCancel(ctx)
	st := &Stream{ID: model.ID(), Gateway: id, View: s.views[id], Context: child, cancel: cancel, key: key, Notifications: make(chan uint64, 1), Requests: make(chan ProxyRequest), pending: make(map[string]*ProxyRequest)}
	s.streams[key] = st
	if method == Status {
		st.View.Connection(st.ID, "online")
	}
	return st, nil
}
func (s *Service) CloseStream(st *Stream) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st.cancel()
	if s.streams[st.key] != st {
		return
	}
	delete(s.streams, st.key)
	if st.key.method == Status {
		st.View.Connection(st.ID, "offline")
	}
}
func (s *Service) Proxy(ctx context.Context, id string, method Method, body any, consume func(any) (bool, error)) (err error) {
	s.mu.Lock()
	st := s.streams[streamKey{id, method}]
	s.mu.Unlock()
	if st == nil {
		return ErrGatewayOffline
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	req := ProxyRequest{ID: model.ID(), Body: body, Context: ctx, replies: make(chan Reply)}
	trace := traceRequest(req)
	s.Record("gRPC."+trace.message+"Req", id, trace.device, trace.request)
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
	st.pending[req.ID] = &req
	st.mu.Unlock()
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
		resp, ok := body.(*pb.StatusResp)
		if !ok || resp == nil || resp.GatewayId != id {
			return true, io.ErrUnexpectedEOF
		}
		out = resp
		return true, nil
	})
	return out, err
}
