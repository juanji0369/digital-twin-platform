package monitoring

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/monitoring/domain"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

var ErrInvalidSnapshot = errors.New("状态快照非法")

type ReportAudit interface {
	Snapshot(context.Context, string, model.Snapshot) error
	Local(context.Context, string, string, any) error
}

type Receiver struct {
	audit   ReportAudit
	timeout time.Duration
}

func NewReceiver(audit ReportAudit, timeout time.Duration) *Receiver {
	return &Receiver{audit: audit, timeout: timeout}
}

func (r *Receiver) Records(ctx context.Context, gateway *Gateway, session, batch string, reportedAt uint64, items []model.Sample) {
	if domain.ValidBatch(batch, reportedAt, items) {
		gateway.applyRecords(session, reportedAt, items)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.timeout)
	defer cancel()
	details := map[string]string{"operation": "collection.report", "reason": "invalid_batch"}
	if err := r.audit.Local(ctx, "app.error", gateway.id, details); err != nil {
		slog.Error("采集报错事件写入失败", "gateway", gateway.id, "error", err)
	}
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
