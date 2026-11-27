package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/storage"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

func (s *Service) Snapshot(id string, snapshot model.Snapshot) error {
	state := records.SnapshotRecord(id, snapshot)
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	// 同一网关重发同一份快照会得到相同的事件 ID，事件库据此跳过重复记录。
	hash := sha256.Sum256(append([]byte(id+"\x00"), raw...))
	details, _ := json.Marshal(map[string]any{"version": snapshot.Version, "status": state.Status})
	// 事件时间沿用网关生成快照的时间，接收时间用 App 当前时间，便于区分上报延迟。
	s.writer.Append(records.Event{ID: hex.EncodeToString(hash[:]), Type: "gRPC.StatusReportReq", GatewayID: &id, OccurredAt: snapshot.Timestamp, ReceivedAt: model.Now(), Details: details})
	return nil
}

type Store interface {
	AppendEvents(context.Context, []records.Event) error
	Events(context.Context, records.Filter) (records.Page[records.Event], error)
}

type Service struct {
	store  Store
	writer *storage.BatchWriter[records.Event]
}

func New(store Store, timeout time.Duration) *Service {
	return &Service{store: store, writer: storage.NewBatchWriter("events", timeout, store.AppendEvents)}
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
	s.writer.Append(e)
}

func (s *Service) Close() {
	s.writer.Close()
}

func (s *Service) Events(ctx context.Context, filter records.Filter) (records.Page[records.Event], error) {
	return s.store.Events(ctx, filter)
}

func (s *Service) Diagnostic(id string, at uint64, line string) {
	details, _ := json.Marshal(map[string]string{"jsonLine": line})
	s.writer.Append(records.Event{ID: model.ID(), GatewayID: &id, Type: "gRPC.DiagnosticLog", OccurredAt: at, ReceivedAt: model.Now(), Details: details})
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
