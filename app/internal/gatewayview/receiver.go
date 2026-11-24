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
	audit ReportAudit
}

func NewReceiver(audit ReportAudit) *Receiver {
	return &Receiver{audit: audit}
}

func (r *Receiver) Snapshot(ctx context.Context, gateway *Gateway, session string, snapshot model.Snapshot) error {
	canonical, valid := domain.NormalizeSnapshot(snapshot)
	if !valid {
		return ErrInvalidSnapshot
	}
	gateway.applyRuntime(session, canonical)
	if err := r.audit.Snapshot(ctx, gateway.id, canonical); err != nil {
		slog.Error("状态事件写入失败", "gateway", gateway.id, "error", err)
	}
	return nil
}
