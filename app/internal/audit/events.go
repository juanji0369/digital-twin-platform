package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

func (s *Service) Snapshot(ctx context.Context, id string, snapshot model.Snapshot) error {
	raw, _ := json.Marshal(snapshot)
	hash := sha256.Sum256(append([]byte(id+"\x00"), raw...))
	details, _ := json.Marshal(map[string]any{"version": snapshot.Version, "status": snapshot.Status})
	return s.store.AppendEvent(ctx, records.Event{ID: hex.EncodeToString(hash[:]), Type: "gateway.status", GatewayID: &id, OccurredAt: snapshot.Timestamp, ReceivedAt: model.Now(), Details: details})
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
	store Store
}

func New(store Store) *Service {
	return &Service{store: store}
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
