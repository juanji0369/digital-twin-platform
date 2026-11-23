package records

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type HistoryRecord struct {
	Sample    model.Sample `json:"sample"`
	StoredAt  uint64       `json:"storedAt"`
	Precision string       `json:"-"`
}

func (s *Store) migrateHistory() error {
	var legacy bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_name='history' AND column_name='record_id')").Scan(&legacy); err != nil || !legacy {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	spec := specs[History]
	_, err = tx.Exec("CREATE TABLE history_upgrade (" + spec.schema + ",archive_id VARCHAR)")
	if err == nil {
		_, err = tx.Exec("INSERT INTO history_upgrade SELECT " + spec.fields + ",archive_id FROM history QUALIFY row_number() OVER(PARTITION BY device_id,property_id,collected_at ORDER BY stored_at DESC,rowid DESC)=1")
	}
	if err == nil {
		_, err = tx.Exec("DROP TABLE history; ALTER TABLE history_upgrade RENAME TO history")
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) WriteHistory(ctx context.Context, batch []HistoryRecord) error {
	items := make([][]any, 0, len(batch))
	for _, r := range batch {
		var f32, f64, code any
		switch {
		case r.Sample.Value == nil:
			code = r.Sample.Code
		case r.Precision == "float64":
			f64 = *r.Sample.Value
		default:
			f32 = float32(*r.Sample.Value)
		}
		items = append(items, []any{r.Sample.DeviceID, r.Sample.PropertyID, r.Sample.Timestamp, f32, f64, r.Precision, code, model.Now()})
	}
	return s.insert(ctx, History, items)
}

func (s *Store) History(ctx context.Context, f Filter) (Page[HistoryRecord], error) {
	if f.Device == "" {
		return Page[HistoryRecord]{}, ErrFilter
	}
	return query(ctx, s, History, f, func(rows *sql.Rows) (HistoryRecord, error) {
		var r HistoryRecord
		var value32, value64 *float64
		var code *string
		err := rows.Scan(&r.Sample.DeviceID, &r.Sample.PropertyID, &r.Sample.Timestamp, &value32, &value64, &r.Precision, &code, &r.StoredAt)
		if code != nil {
			r.Sample.Code = *code
		} else if value64 != nil {
			r.Sample.Value = value64
			r.Sample.TransformType = "float64"
		} else {
			r.Sample.Value = value32
		}
		return r, err
	})
}

type Event struct {
	ID         string          `json:"eventId"`
	Type       string          `json:"type"`
	GatewayID  *string         `json:"gatewayId"`
	DeviceID   *string         `json:"deviceId"`
	PropertyID *string         `json:"propertyId"`
	OccurredAt uint64          `json:"occurredAt"`
	ReceivedAt uint64          `json:"receivedAt"`
	StoredAt   uint64          `json:"storedAt"`
	Details    json.RawMessage `json:"details"`
}

// AppendEvent 同时检查近期表和已归档事件。重复上报与首次提交返回相同的业务成功。
func (s *Store) AppendEvent(ctx context.Context, e Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	from, err := s.source(ctx, tx, Events, e.OccurredAt, e.OccurredAt+1)
	if err != nil {
		return err
	}
	var existing string
	err = tx.QueryRowContext(ctx, "SELECT event_id FROM "+from+" WHERE event_id=? LIMIT 1", e.ID).Scan(&existing)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO events ("+specs[Events].fields+") VALUES(?,?,?,?,?,?,?,?,?)",
		e.ID, e.Type, e.GatewayID, e.DeviceID, e.PropertyID, e.OccurredAt, e.ReceivedAt, model.Now(), string(e.Details))
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Events(ctx context.Context, f Filter) (Page[Event], error) {
	return query(ctx, s, Events, f, func(rows *sql.Rows) (Event, error) {
		var e Event
		var details string
		err := rows.Scan(&e.ID, &e.Type, &e.GatewayID, &e.DeviceID, &e.PropertyID, &e.OccurredAt, &e.ReceivedAt, &e.StoredAt, &details)
		e.Details = json.RawMessage(details)
		return e, err
	})
}
