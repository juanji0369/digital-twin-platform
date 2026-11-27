package grpcclient

import (
	"context"
	"errors"
	"sync"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/spool"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
)

var errUnavailable = errors.New("上报流不可用")

type outlet[T any] struct {
	mu   sync.RWMutex
	send func(context.Context, *T) error
}

func (o *outlet[T]) set(f func(context.Context, *T) error) { o.mu.Lock(); o.send = f; o.mu.Unlock() }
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
	return g.samples.submit(ctx, r)
}
func (g *Client) SendPriority(ctx context.Context, r *pb.CollectionReportReq) error {
	return g.priority.submit(ctx, r)
}
func (g *Client) SendSnapshot(ctx context.Context, r *pb.StatusReportReq) error {
	return g.snapshots.submit(ctx, r)
}

// 取消流会解除阻塞的 Send；返回后重连循环再打开本方法的新流。
func sendWithin(ctx context.Context, limit time.Duration, cancel context.CancelFunc, send func() error) error {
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

func live[T any](ctx context.Context, open openStream[T], o *outlet[T], limit time.Duration, ready func()) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	st, err := open(ctx)
	if err != nil {
		return err
	}
	if _, err = st.Header(); err != nil {
		return err
	}
	var writing sync.Mutex
	o.set(func(parent context.Context, m *T) error {
		writing.Lock()
		defer writing.Unlock()
		return sendWithin(parent, limit, cancel, func() error { return st.Send(m) })
	})
	defer o.set(nil)
	done := streamEnd(st)
	if ready != nil {
		ready()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-done:
		return err
	}
}
func (g *Client) priorityStream(ctx context.Context, c pb.GatewayServiceClient) error {
	ctx, end := context.WithCancelCause(ctx)
	cancel := func() { end(context.Canceled) }
	defer cancel()
	st, err := c.ReportPrioritySamples(ctx)
	if err != nil {
		return err
	}
	if _, err = st.Header(); err != nil {
		return err
	}
	receipts, ended := receive(ctx, st.Recv)
	// 一个上报任务顺序提交批次。迟来的回执仅可确认同一批次。
	g.priority.set(func(parent context.Context, r *pb.CollectionReportReq) error {
		id := model.ID()
		if err := sendWithin(parent, g.Timeout, cancel, func() error { return st.Send(&pb.PrioritySampleReport{BatchId: id, Report: r}) }); err != nil {
			return err
		}
		wait, stop := context.WithTimeout(parent, g.Timeout)
		defer stop()
		for {
			select {
			case <-wait.Done():
				return wait.Err()
			case <-ctx.Done():
				return context.Cause(ctx)
			case receipt := <-receipts:
				if receipt.BatchId == id {
					return nil
				}
			}
		}
	})
	defer g.priority.set(nil)
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case err := <-ended:
		end(err)
		return err
	}
}
func historical[T any, P interface {
	*T
	proto.Message
}](ctx context.Context, g *Client, open openStream[T], q spool.Queue) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	st, err := open(ctx)
	if err != nil {
		return err
	}
	if _, err = st.Header(); err != nil {
		return err
	}
	done := streamEnd(st)
	// 建流后先排空已有缓存，之后等待新条目或数据库恢复的通知。
	op := "replay.samples"
	if q == spool.Snapshots {
		op = "replay.snapshots"
	}
	var entries []spool.Entry
	for ctx.Err() == nil {
		entries, err = g.Cache.ReadBatch(ctx, q, entries[:0])
		if err != nil {
			if ctx.Err() == nil {
				g.Runtime.CacheResult(op, err)
			}
			return err
		}
		if len(entries) == 0 {
			if g.Cache.IsOpen() {
				g.Runtime.CacheResult(op, nil)
			}
			select {
			case err := <-done:
				return err
			case <-ctx.Done():
				return ctx.Err()
			case <-g.Cache.Wake(q):
				continue
			}
		}
		for _, entry := range entries {
			v := new(T)
			if err = proto.Unmarshal(entry.Data, P(v)); err != nil {
				return err
			}
			if err = sendWithin(ctx, g.Timeout, cancel, func() error { return st.Send(v) }); err != nil {
				return err
			}
			err = g.Cache.Remove(ctx, q, entry.ID)
			if ctx.Err() == nil {
				g.Runtime.CacheResult(op, err)
			}
			if err != nil {
				return err
			}
		}
		clear(entries)
	}
	return ctx.Err()
}
func (g *Client) syncStatus(ctx context.Context, c pb.GatewayServiceClient) error {
	st, err := c.SyncStatus(ctx)
	if err != nil {
		return err
	}
	for {
		m, err := st.Recv()
		if err != nil {
			return err
		}
		s := g.Runtime.Snapshot()
		if err = st.Send(&pb.GatewayStatusMessage{RequestId: m.RequestId, StatusResp: &pb.StatusResp{GatewayId: g.ID, Timestamp: s.Timestamp, Version: s.Version, Status: wire.Runtime(s.Status)}}); err != nil {
			return err
		}
	}
}
func (g *Client) diagnosticStream(ctx context.Context, c pb.GatewayServiceClient) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	st, err := c.ReportDiagnosticLogs(ctx)
	if err != nil {
		return err
	}
	if _, err = st.Header(); err != nil {
		return err
	}
	done := streamEnd(st)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-done:
			return err
		case m := <-g.Logs:
			if err = sendWithin(ctx, g.Timeout, cancel, func() error { return st.Send(m) }); err != nil {
				return err
			}
		}
	}
}
func (g *Client) Diagnostic(line string) {
	select {
	case g.Logs <- &pb.DiagnosticLog{Timestamp: model.Now(), JsonLine: line}:
	default:
	}
}
func receive[T any](ctx context.Context, recv func() (T, error)) (<-chan T, <-chan error) {
	messages := make(chan T)
	errs := make(chan error, 1)
	// 阻塞收包在独立协程执行，主循环才能同时处理主动上报。
	go func() {
		for {
			m, err := recv()
			if err != nil {
				errs <- err
				return
			}
			// 消息暂时无人接收时仍监听取消信号，断流后后台协程可以退出。
			select {
			case messages <- m:
			case <-ctx.Done():
				return
			}
		}
	}()
	return messages, errs
}
