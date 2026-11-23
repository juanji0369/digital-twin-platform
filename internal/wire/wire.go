package wire

import (
	"context"
	"sync"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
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

func Issue(i model.Issue) *pb.ConnectionIssue {
	return &pb.ConnectionIssue{DeviceId: i.DeviceID, CommunicationId: i.CommunicationID, Status: i.Status}
}
func IssueModel(i *pb.ConnectionIssue) model.Issue {
	return model.Issue{DeviceID: i.GetDeviceId(), CommunicationID: i.GetCommunicationId(), State: model.State{Status: i.GetStatus()}}
}

func Runtime(r model.Runtime) *pb.RuntimeStatus {
	out := &pb.RuntimeStatus{DeviceTotal: r.DeviceTotal, ConnectionTotal: r.ConnectionTotal, PropertyTotal: r.PropertyTotal,
		Storage: &pb.StorageStatus{LogFile: r.Storage.Log.Status, ConfigDatabase: r.Storage.Config.Status, CollectionDatabase: r.Storage.Collection.Status}}
	for _, i := range r.ConnectionIssues {
		out.ConnectionIssues = append(out.ConnectionIssues, Issue(i))
	}
	return out
}

func RuntimeModel(r *pb.RuntimeStatus) model.Runtime {
	issues := make([]model.Issue, 0, len(r.GetConnectionIssues()))
	for _, item := range r.GetConnectionIssues() {
		issues = append(issues, IssueModel(item))
	}
	return model.Runtime{
		DeviceTotal: r.GetDeviceTotal(), ConnectionTotal: r.GetConnectionTotal(), PropertyTotal: r.GetPropertyTotal(),
		ConnectionIssues: issues,
		Storage: model.Storage{
			Log: model.State{Status: r.GetStorage().GetLogFile()}, Config: model.State{Status: r.GetStorage().GetConfigDatabase()},
			Collection: model.State{Status: r.GetStorage().GetCollectionDatabase()},
		},
	}
}

func HistoryStatus(r records.RuntimeStatus) *pb.RuntimeStatus {
	out := &pb.RuntimeStatus{DeviceTotal: r.DeviceTotal, ConnectionTotal: r.ConnectionTotal, PropertyTotal: r.PropertyTotal, Storage: &pb.StorageStatus{ConfigDatabase: r.Storage.Config, CollectionDatabase: r.Storage.Collection, LogFile: r.Storage.Log}}
	for _, i := range r.Issues {
		out.ConnectionIssues = append(out.ConnectionIssues, &pb.ConnectionIssue{DeviceId: i.DeviceID, CommunicationId: i.CommunicationID, Status: i.Status})
	}
	return out
}
