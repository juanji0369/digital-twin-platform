package wire

import (
	"context"
	"fmt"
	"sort"
	"sync"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Message interface {
	GetRequestId() string
	GetCode() uint32
	GetMessage() string
}

// Stream 为单个连接提供串行写入和独立请求关联；连接结束会释放所有等待方。
type Stream[Out Message, In Message] struct {
	ctx     context.Context
	cancel  context.CancelFunc
	out     chan outgoing[Out]
	mu      sync.Mutex
	pending map[string]chan In
}

type outgoing[T any] struct {
	ctx     context.Context
	message T
	done    chan error
}

func New[Out Message, In Message](ctx context.Context, send func(Out) error) *Stream[Out, In] {
	ctx, cancel := context.WithCancel(ctx)
	s := &Stream[Out, In]{ctx: ctx, cancel: cancel, out: make(chan outgoing[Out], 64), pending: make(map[string]chan In)}
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-s.out:
				if m.ctx.Err() != nil {
					continue
				}
				err := send(m.message)
				m.done <- err
				if err != nil {
					return
				}
			}
		}
	}()
	return s
}

func (s *Stream[Out, In]) Context() context.Context { return s.ctx }
func (s *Stream[Out, In]) Close()                   { s.cancel() }

func (s *Stream[Out, In]) Send(ctx context.Context, m Out) error {
	done := make(chan error, 1)
	if s.ctx.Err() != nil {
		return status.Error(codes.Unavailable, "网关流已关闭")
	}
	select {
	case <-s.ctx.Done():
		return status.Error(codes.Unavailable, "网关流已关闭")
	case <-ctx.Done():
		return status.FromContextError(ctx.Err()).Err()
	case s.out <- outgoing[Out]{ctx, m, done}:
	}
	select {
	case <-s.ctx.Done():
		return status.Error(codes.Unavailable, "网关流已关闭")
	case <-ctx.Done():
		return status.FromContextError(ctx.Err()).Err()
	case err := <-done:
		return err
	}
}

func (s *Stream[Out, In]) Call(ctx context.Context, m Out) (In, error) {
	var zero In
	id := m.GetRequestId()
	// 发送前登记关联 ID，防止对端快速响应时接收协程找不到等待者。
	ch := make(chan In, 1)
	s.mu.Lock()
	s.pending[id] = ch
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.pending, id); s.mu.Unlock() }()
	if err := s.Send(ctx, m); err != nil {
		return zero, err
	}
	select {
	case <-s.ctx.Done():
		return zero, status.Error(codes.Unavailable, "网关流已关闭")
	case <-ctx.Done():
		return zero, status.FromContextError(ctx.Err()).Err()
	case r := <-ch:
		if r.GetCode() != 0 {
			return zero, status.Error(codes.Code(r.GetCode()), r.GetMessage())
		}
		return r, nil
	}
}

func (s *Stream[Out, In]) Resolve(r In) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ch := s.pending[r.GetRequestId()]; ch != nil {
		select {
		case ch <- r:
		default:
		}
	}
}

func Sample(s model.Sample) *pb.Sample {
	out := &pb.Sample{DeviceId: s.DeviceID, PropertyId: s.PropertyID, Timestamp: s.Timestamp}
	switch {
	case s.Value == nil:
		out.Result = &pb.Sample_Code{Code: s.Code}
	case s.TransformType == "float64":
		out.Result = &pb.Sample_ValueFloat64{ValueFloat64: *s.Value}
	default:
		out.Result = &pb.Sample_Value{Value: float32(*s.Value)}
	}
	return out
}

func SampleModel(s *pb.Sample) model.Sample {
	out := model.Sample{DeviceID: s.GetDeviceId(), PropertyID: s.GetPropertyId(), Timestamp: s.GetTimestamp()}
	switch v := s.GetResult().(type) {
	case *pb.Sample_Code:
		out.Code = v.Code
	case *pb.Sample_Value:
		value := float64(v.Value)
		out.Value = &value
	case *pb.Sample_ValueFloat64:
		out.Value = &v.ValueFloat64
		out.TransformType = "float64"
	}
	return out
}

func State(s model.State) *pb.StorageState {
	return &pb.StorageState{Status: s.Status, Timestamp: s.Timestamp}
}
func StateModel(s *pb.StorageState) model.State {
	return model.State{Status: s.GetStatus(), Timestamp: s.GetTimestamp()}
}
func Issue(i model.Issue) *pb.ConnectionIssue {
	return &pb.ConnectionIssue{DeviceId: i.DeviceID, CommunicationId: i.CommunicationID, Timestamp: i.Timestamp, Status: i.Status}
}
func IssueModel(i *pb.ConnectionIssue) model.Issue {
	return model.Issue{DeviceID: i.GetDeviceId(), CommunicationID: i.GetCommunicationId(), State: model.State{Status: i.GetStatus(), Timestamp: i.GetTimestamp()}}
}

func Runtime(r model.Runtime) *pb.RuntimeStatus {
	out := &pb.RuntimeStatus{DeviceTotal: r.DeviceTotal, ConnectionTotal: r.ConnectionTotal, PropertyTotal: r.PropertyTotal,
		Storage: &pb.StorageStatus{ConfigDatabase: State(r.Storage.Config), CollectionDatabase: State(r.Storage.Collection)}}
	for _, i := range r.ConnectionIssues {
		out.ConnectionIssues = append(out.ConnectionIssues, Issue(i))
	}
	return out
}

func RuntimeModel(r *pb.RuntimeStatus) (model.Runtime, error) {
	if r == nil || r.GetStorage().GetConfigDatabase() == nil || r.GetStorage().GetCollectionDatabase() == nil {
		return model.Runtime{}, fmt.Errorf("运行快照缺少存储状态")
	}
	out := model.Runtime{DeviceTotal: r.DeviceTotal, ConnectionTotal: r.ConnectionTotal, PropertyTotal: r.PropertyTotal,
		ConnectionIssues: []model.Issue{}, Storage: model.Storage{Config: StateModel(r.Storage.ConfigDatabase), Collection: StateModel(r.Storage.CollectionDatabase)}}
	if out.Storage.Config.Status == "" || out.Storage.Config.Timestamp == 0 || out.Storage.Collection.Status == "" || out.Storage.Collection.Timestamp == 0 {
		return model.Runtime{}, fmt.Errorf("存储状态不完整")
	}
	seen := map[[2]string]bool{}
	for _, i := range r.ConnectionIssues {
		issue := IssueModel(i)
		key := [2]string{issue.DeviceID, issue.CommunicationID}
		if seen[key] || issue.DeviceID == "" || issue.CommunicationID == "" || issue.Status == "" || issue.Status == "OK" || issue.Timestamp == 0 {
			return model.Runtime{}, fmt.Errorf("连接状态不完整或重复")
		}
		seen[key] = true
		out.ConnectionIssues = append(out.ConnectionIssues, issue)
	}
	sort.Slice(out.ConnectionIssues, func(i, j int) bool {
		a, b := out.ConnectionIssues[i], out.ConnectionIssues[j]
		if a.DeviceID != b.DeviceID {
			return a.DeviceID < b.DeviceID
		}
		return a.CommunicationID < b.CommunicationID
	})
	return out, nil
}
