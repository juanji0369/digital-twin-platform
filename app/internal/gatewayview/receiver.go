package gatewayview

import (
	"context"
	"errors"
	"log/slog"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/gatewayview/domain"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

var ErrInvalidSnapshot = errors.New("状态快照非法")

type ReportAudit interface {
	Snapshot(context.Context, string, model.Snapshot) error
}

type Receiver struct {
	events *GatewayEvents
}

func NewReceiver(events *GatewayEvents, audit ReportAudit) *Receiver {
	events.Snapshots.Subscribe(func(r SnapshotReport) {
		if err := audit.Snapshot(r.Context, r.Gateway.id, r.Snapshot); err != nil {
			slog.Error("状态事件写入失败", "gateway", r.Gateway.id, "error", err)
		}
	})
	return &Receiver{events}
}

func (r *Receiver) Snapshot(ctx context.Context, gateway *Gateway, session string, snapshot model.Snapshot) error {
	canonical, valid := domain.NormalizeSnapshot(snapshot)
	if !valid {
		return ErrInvalidSnapshot
	}
	// 实时视图会过滤过期快照。审计仍接收每份合法上报，重复记录由事件库识别。
	r.events.Snapshots.Publish(SnapshotReport{ctx, gateway, session, canonical})
	return nil
}
