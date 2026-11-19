package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

func Snapshot(ctx context.Context, store *records.Store, id string, s model.Snapshot) error {
	raw, _ := json.Marshal(s)
	hash := sha256.Sum256(append([]byte(id+"\x00"), raw...))
	details, _ := json.Marshal(map[string]any{"version": s.Version, "status": s.Status})
	return store.AppendEvent(ctx, records.Event{ID: hex.EncodeToString(hash[:]), Type: "gateway.status", GatewayID: &id, OccurredAt: s.Timestamp, ReceivedAt: model.Now(), Details: details})
}

func Local(ctx context.Context, store *records.Store, kind, id string, details any) error {
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	now := model.Now()
	return store.AppendEvent(ctx, records.Event{ID: model.ID(), Type: kind, GatewayID: &id, OccurredAt: now, ReceivedAt: now, Details: raw})
}
