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
	hash := sha256.Sum256(append([]byte(id+"\x00"), raw...))
	details, _ := json.Marshal(map[string]any{"version": snapshot.Version, "status": state.Status})
	return s.store.AppendEvent(ctx, records.Event{ID: hex.EncodeToString(hash[:]), Type: "gRPC.StatusReportReq", GatewayID: &id, OccurredAt: snapshot.Timestamp, ReceivedAt: model.Now(), Details: details})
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

// 以消息产生时间入队，避免写库延迟影响接口响应及事件时间。
func (s *Service) Publish(kind, gateway string, details any) {
	data, err := json.Marshal(details)
	if err != nil {
		slog.Error("审计事件编码失败", "type", kind, "error", err)
		return
	}
	at := model.Now()
	e := records.Event{ID: model.ID(), Type: kind, Details: data, OccurredAt: at, ReceivedAt: at}
	if gateway != "" {
		e.GatewayID = &gateway
	}
	s.queue.L.Lock()
	defer s.queue.L.Unlock()
	if !s.closing {
		s.pending = append(s.pending, e)
		s.queue.Signal()
	}
}

func (s *Service) writeEvents() {
	defer close(s.done)
	for {
		s.queue.L.Lock()
		for len(s.pending) == 0 && !s.closing {
			s.queue.Wait()
		}
		batch := s.pending
		s.pending = nil
		closing := s.closing
		s.queue.L.Unlock()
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
	s.closing = true
	s.queue.Signal()
	s.queue.L.Unlock()
	<-s.done
}

func (s *Service) Events(ctx context.Context, filter records.Filter) (records.Page[records.Event], error) {
	return s.store.Events(ctx, filter)
}

func (s *Service) Operation(ctx context.Context, id, operation, actor string, version uint64, changes any) {
	// 写入已提交操作的审计，即使浏览器已断开，也给它独立的超时。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	details := map[string]any{"operation": operation, "username": actor, "version": version}
	if changes != nil {
		details["changes"] = changes
	}
	if err := s.Local(ctx, "app.operation", id, details); err != nil {
		slog.Error("操作事件写入失败", "gateway", id, "operation", operation, "error", err)
	}
}
