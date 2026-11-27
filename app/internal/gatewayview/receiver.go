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
	save := func(r SnapshotReport) {
		if err := audit.Snapshot(r.Context, r.Gateway.id, r.Snapshot); err != nil {
			slog.Error("状态事件写入失败", "gateway", r.Gateway.id, "error", err)
		}
	}
	events.Snapshots.Subscribe(save)
	events.HistoricalSnapshots.Subscribe(save)
	return &Receiver{events}
}

func (r *Receiver) Snapshot(ctx context.Context, gateway *Gateway, snapshot model.Snapshot, historical bool) error {
	canonical, valid := domain.NormalizeSnapshot(snapshot)
	if !valid {
		return ErrInvalidSnapshot
	}
	// 实时视图会过滤过期快照。审计仍接收每份合法上报，重复记录由事件库识别。
	event := SnapshotReport{ctx, gateway, canonical}
	if historical {
		r.events.HistoricalSnapshots.Publish(event)
	} else {
		r.events.Snapshots.Publish(event)
	}
	return nil
}
