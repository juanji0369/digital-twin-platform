package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

func (s *Service) Snapshot(ctx context.Context, id string, snapshot model.Snapshot) error {
	state := records.SnapshotRecord(id, snapshot)
	raw, _ := json.Marshal(state)
	// 同一网关重发同一份快照会得到相同的事件 ID，事件库据此跳过重复记录。
	hash := sha256.Sum256(append([]byte(id+"\x00"), raw...))
	details, _ := json.Marshal(map[string]any{"version": snapshot.Version, "status": state.Status})
	// 事件时间沿用网关生成快照的时间，接收时间用 App 当前时间，便于区分上报延迟。
	s.enqueue(records.Event{ID: hex.EncodeToString(hash[:]), Type: "gRPC.StatusReportReq", GatewayID: &id, OccurredAt: snapshot.Timestamp, ReceivedAt: model.Now(), Details: details})
	return nil
}

func (s *Service) Local(ctx context.Context, kind, id string, details any) error {
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	now := model.Now()
	return s.store.AppendEvent(ctx, records.Event{ID: model.ID(), Type: kind, GatewayID: &id, OccurredAt: now, ReceivedAt: now, Details: raw})
}

type Store interface {
	AppendEvent(context.Context, records.Event) error
	Events(context.Context, records.Filter) (records.Page[records.Event], error)
}

type Service struct {
	store   Store
	queue   *sync.Cond
	pending []records.Event
	closing bool
	done    chan struct{}
}

func New(store Store) *Service {
	s := &Service{store: store, queue: sync.NewCond(&sync.Mutex{}), done: make(chan struct{})}
	go s.writeEvents()
	return s
}

func (s *Service) Publish(kind, gateway string, details any) {
	s.PublishDevice(kind, gateway, "", details)
}

func (s *Service) PublishDevice(kind, gateway, device string, details any) {
	data, err := json.Marshal(details)
	if err != nil {
		slog.Error("审计事件编码失败", "type", kind, "error", err)
		return
	}
	// 在事件入队前记录发生时间，后台写库排队的时长不会改变事件时间。
	at := model.Now()
	e := records.Event{ID: model.ID(), Type: kind, Details: data, OccurredAt: at, ReceivedAt: at}
	if gateway != "" {
		e.GatewayID = &gateway
	}
	if device != "" {
		e.DeviceID = &device
	}
	s.enqueue(e)
}

func (s *Service) enqueue(e records.Event) {
	s.queue.L.Lock()
	defer s.queue.L.Unlock()
	// 持有同一把锁追加事件并唤醒写入协程，关闭开始后停止接收新事件。
	if !s.closing {
		s.pending = append(s.pending, e)
		s.queue.Signal()
	}
}

func (s *Service) writeEvents() {
	defer close(s.done)
	for {
		s.queue.L.Lock()
		// 没有任务时休眠。被唤醒后重新检查队列和关闭标记。
		for len(s.pending) == 0 && !s.closing {
			s.queue.Wait()
		}
		// 在锁内取走待写事件，将空队列留给新请求，再解锁逐条写库。
		batch := s.pending
		s.pending = nil
		closing := s.closing
		s.queue.L.Unlock()
		// 每条事件独立计时写入，单条写入失败时记录错误并继续处理本批的其余事件。
		for _, e := range batch {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := s.store.AppendEvent(ctx, e)
			cancel()
			if err != nil {
				slog.Error("审计事件写入失败", "type", e.Type, "error", err)
			}
		}
		if closing {
			return
		}
	}
}

func (s *Service) Close() {
	s.queue.L.Lock()
	// 关闭时唤醒写入协程，让它处理完已入队的事件后再退出。
	s.closing = true
	s.queue.Signal()
	s.queue.L.Unlock()
	<-s.done
}

func (s *Service) Events(ctx context.Context, filter records.Filter) (records.Page[records.Event], error) {
	return s.store.Events(ctx, filter)
}

func (s *Service) Diagnostic(id string, at uint64, line string) {
	details, _ := json.Marshal(map[string]string{"jsonLine": line})
	s.enqueue(records.Event{ID: model.ID(), GatewayID: &id, Type: "gRPC.DiagnosticLog", OccurredAt: at, ReceivedAt: model.Now(), Details: details})
}

// 接口返回与审计写入共用的事件契约，按名称排序供管理端筛选。
func EventTypes() []string {
	return []string{
		"api.req",
		"api.resp",
		"config.publish",
		"gRPC.CollectionReportReq",
		"gRPC.ConfigReq",
		"gRPC.ConfigResp",
		"gRPC.ConfigVersionNotification",
		"gRPC.Connect",
		"gRPC.DiagnosticLog",
		"gRPC.Disconnect",
		"gRPC.StatusReportReq",
		"gRPC.StatusReq",
		"gRPC.StatusResp",
		"gateway.create",
		"gateway.delete",
		"gateway.rotateToken",
		"runtime.gatewaySendError",
		"runtime.gatewayTimeout",
		"runtime.internalError",
		"runtime.storageError",
		"ws.connect",
		"ws.disconnect",
		"ws.error",
		"ws.gatewayCreated",
		"ws.gatewayDeleted",
		"ws.samplesReported",
		"ws.setSampleSubscriptions",
		"ws.snapshot",
	}
}
