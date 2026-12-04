package grpcclient

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/juanji0369/digital-twin-platform/api/gatewayrpc"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

var errUnavailable = errors.New("上报流不可用")

type outlet[T any] struct {
	mu   sync.RWMutex
	send func(context.Context, *T) error
}

func (o *outlet[T]) set(send func(context.Context, *T) error) {
	o.mu.Lock()
	o.send = send
	o.mu.Unlock()
}

func (o *outlet[T]) submit(ctx context.Context, m *T) error {
	o.mu.RLock()
	f := o.send
	o.mu.RUnlock()
	if f == nil {
		return errUnavailable
	}
	return f(ctx, m)
}

func (g *Client) SendSamples(ctx context.Context, r *pb.CollectionReportReq) error {
	return g.samples.send(ctx, r)
}

func (g *Client) SendPriority(ctx context.Context, r *pb.CollectionReportReq) error {
	return g.priority.submit(ctx, r)
}

func (g *Client) SendSnapshot(ctx context.Context, r *pb.StatusReportReq) error {
	return g.snapshots.send(ctx, r)
}

// 取消流会解除阻塞的 Send；返回后重连循环再打开本方法的新流。
func sendWithin(ctx context.Context, limit time.Duration, cancel context.CancelFunc, send func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline, stop := context.WithTimeout(ctx, limit)
	defer stop()
	detached := context.AfterFunc(deadline, cancel)
	err := send()
	detached()
	if deadline.Err() != nil {
		return deadline.Err()
	}
	return err
}

func streamEnd[T any](st grpc.ClientStreamingClient[T, emptypb.Empty]) <-chan error {
	done := make(chan error, 1)
	go func() { done <- st.RecvMsg(new(emptypb.Empty)) }()
	return done
}

type openStream[T any] func(context.Context, ...grpc.CallOption) (grpc.ClientStreamingClient[T, emptypb.Empty], error)

// 每条实时流只有一个上报任务写入。排空在周期任务退出后接手同一条流。
type liveOutlet[T any] struct {
	current atomic.Pointer[liveStream[T]]
}

type liveStream[T any] struct {
	stream  grpc.ClientStreamingClient[T, emptypb.Empty]
	cancel  context.CancelFunc
	timeout time.Duration
	done    chan struct{}
	result  error // done 关闭后可读
}

func (o *liveOutlet[T]) send(ctx context.Context, m *T) error {
	s := o.current.Load()
	if s == nil {
		return errUnavailable
	}
	return s.send(ctx, m)
}

func (s *liveStream[T]) send(ctx context.Context, m *T) error {
	return sendWithin(ctx, s.timeout, s.cancel, func() error {
		err := s.stream.Send(m)
		// 对端拒绝批次时，Send 可能只返回 EOF，具体状态由唯一的收包方读取。
		if errors.Is(err, io.EOF) {
			<-s.done
			if s.result != nil {
				return s.result
			}
		}
		return err
	})
}

func (g *Client) FinishSamples(ctx context.Context, tail []*pb.CollectionReportReq) error {
	s := g.samples.current.Load()
	if s == nil {
		return errUnavailable
	}
	// 固定当前流，重连产生的新流不能确认上一条流上的尾批。
	for _, r := range tail {
		if err := s.send(ctx, r); err != nil {
			return err
		}
	}
	return sendWithin(ctx, s.timeout, s.cancel, func() error {
		if err := s.stream.CloseSend(); err != nil {
			return err
		}
		<-s.done
		return s.result
	})
}

func live[T any](ctx context.Context, open openStream[T], o *liveOutlet[T], limit time.Duration, ready func()) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	st, err := open(ctx)
	if err != nil {
		return err
	}
	if _, err = st.Header(); err != nil {
		return err
	}
	s := &liveStream[T]{stream: st, cancel: cancel, timeout: limit, done: make(chan struct{})}
	o.current.Store(s)
	defer o.current.Store(nil)
	if ready != nil {
		ready()
	}
	s.result = st.RecvMsg(new(emptypb.Empty))
	close(s.done)
	return s.result
}
