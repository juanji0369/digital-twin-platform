package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/lib/pq"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

type Store struct {
	DB    *sql.DB
	limit uint64
}

func Open(ctx context.Context, url string, days, limit uint64) (*Store, error) {
	if url == "" {
		return nil, fmt.Errorf("需要 APP_DATABASE_URL")
	}
	db, err := sql.Open("postgres", url)
	if err != nil {
		return nil, err
	}
	var installed bool
	if err = db.QueryRowContext(ctx, "SELECT EXISTS (SELECT FROM pg_extension WHERE extname='timescaledb')").Scan(&installed); err == nil && !installed {
		err = fmt.Errorf("目标数据库需要执行 CREATE EXTENSION IF NOT EXISTS timescaledb;")
	}
	if err == nil {
		err = initialize(ctx, db, days)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db, limit}, nil
}

func initialize(ctx context.Context, db *sql.DB, days uint64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS events(
 event_id text NOT NULL,type text NOT NULL,gateway_id text,device_id text,property_id text,
 occurred_at timestamptz NOT NULL,received_at timestamptz NOT NULL,details jsonb NOT NULL,PRIMARY KEY(occurred_at,event_id));
 CREATE INDEX IF NOT EXISTS events_by_type ON events(type,occurred_at,event_id);
 CREATE TABLE IF NOT EXISTS sample_history(
 gateway_id text NOT NULL,device_id text NOT NULL,property_id text NOT NULL,collected_at timestamptz NOT NULL,version bigint NOT NULL,
 value_float32 real,value_float64 double precision,code text,CHECK(num_nonnulls(value_float32,value_float64,code)=1),
 PRIMARY KEY(gateway_id,device_id,collected_at,property_id));
 CREATE TABLE IF NOT EXISTS status_snapshot_history(
 gateway_id text NOT NULL,snapshot_at timestamptz NOT NULL,snapshot_id bigserial,version bigint NOT NULL,status jsonb NOT NULL,
 PRIMARY KEY(gateway_id,snapshot_at,snapshot_id));`)
	if err != nil {
		return err
	}
	for _, t := range []struct {
		name, clock string
		days        uint64
	}{{"events", "occurred_at", days}, {"sample_history", "collected_at", 7}, {"status_snapshot_history", "snapshot_at", 7}} {
		if _, err = tx.ExecContext(ctx, "SELECT create_hypertable($1::regclass,$2::name,chunk_time_interval=>interval '1 day',if_not_exists=>true)", t.name, t.clock); err != nil {
			return err
		}
		// 部署可以修改事件保留天数；已有策略的保留周期也随配置更新。
		if _, err = tx.ExecContext(ctx, "SELECT add_retention_policy($1::regclass, $2::interval,if_not_exists=>true)", t.name, fmt.Sprintf("%d days", t.days)); err != nil {
			return err
		}
		if t.name == "events" {
			_, err = tx.ExecContext(ctx, `SELECT alter_job(job_id,config=>config || jsonb_build_object('drop_after',$1::text))
   FROM timescaledb_information.jobs WHERE hypertable_schema=current_schema() AND hypertable_name='events' AND proc_name='policy_retention' AND (config->>'drop_after')::interval <> $1::interval`, fmt.Sprintf("%d days", days))
			if err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (s *Store) Maintain(ctx context.Context) error {
	// 找出超过条数上限的最新一条，连同它所属 UTC 日期及更早日期一起清理。
	_, err := s.DB.ExecContext(ctx, `DELETE FROM events WHERE occurred_at < (SELECT (date_trunc('day',occurred_at AT TIME ZONE 'UTC') + interval '1 day') AT TIME ZONE 'UTC' FROM events ORDER BY occurred_at DESC,event_id DESC OFFSET $1 LIMIT 1)`, s.limit)
	return err
}
func at(ms uint64) time.Time { return time.UnixMilli(int64(ms)).UTC() }

func (s *Store) AppendEvent(ctx context.Context, e records.Event) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO events(event_id,type,gateway_id,device_id,property_id,occurred_at,received_at,details)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`, e.ID, e.Type, e.GatewayID, e.DeviceID, e.PropertyID, at(e.OccurredAt), at(e.ReceivedAt), string(e.Details))
	return err
}
func (s *Store) WriteSamples(ctx context.Context, id string, version uint64, items []model.Sample) error {
	if len(items) == 0 {
		return nil
	}
	// 一批一次往返。各列按相同样点顺序展开，数值和错误码使用 SQL NULL 区分。
	devices := make([]string, len(items))
	properties := make([]string, len(items))
	times := make([]time.Time, len(items))
	low := make([]*float32, len(items))
	high := make([]*float64, len(items))
	codes := make([]*string, len(items))
	for i, p := range items {
		devices[i], properties[i], times[i] = p.DeviceID, p.PropertyID, at(p.Timestamp)
		switch {
		case p.Value == nil:
			codes[i] = &p.Code
		case p.TransformType == "float64":
			high[i] = p.Value
		default:
			n := float32(*p.Value)
			low[i] = &n
		}
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO sample_history(gateway_id,version,device_id,property_id,collected_at,value_float32,value_float64,code)
 SELECT $1,$2,s.* FROM unnest($3::text[],$4::text[],$5::timestamptz[],$6::real[],$7::double precision[],$8::text[]) AS s
 ON CONFLICT(gateway_id,device_id,collected_at,property_id) DO UPDATE SET version=excluded.version,
 value_float32=excluded.value_float32,value_float64=excluded.value_float64,code=excluded.code`, id, version, pq.Array(devices), pq.Array(properties), pq.Array(times), pq.Array(low), pq.Array(high), pq.Array(codes))
	return err
}

func (s *Store) WriteSnapshot(ctx context.Context, r records.StatusRecord) error {
	raw, err := json.Marshal(r.Status)
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 实时快照和补传可能同时到达，按网关串行检查完整 JSON，避免重复入库。
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", r.GatewayID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO status_snapshot_history(gateway_id,snapshot_at,version,status)
 SELECT $1,$2,$3,$4 WHERE NOT EXISTS(SELECT FROM status_snapshot_history WHERE gateway_id=$1 AND snapshot_at=$2 AND version=$3 AND status=$4)`, r.GatewayID, at(r.Timestamp), r.Version, string(raw))
	if err != nil {
		return err
	}
	return tx.Commit()
}

func query[T any](ctx context.Context, s *Store, f records.Filter, fields, from, order string, args []any, scan func(*sql.Rows) (T, error)) (records.Page[T], error) {
	p := records.Page[T]{Data: []T{}, Page: max(f.Page, 1), Size: f.Size}
	if f.From >= f.To || f.To > math.MaxInt64 || f.Size == 0 || f.Size > 1000 {
		return p, records.ErrFilter
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, "SELECT count(*) "+from, args...).Scan(&p.Total); err != nil {
		return p, err
	}
	offset := uint64(p.Page-1) * uint64(p.Size)
	if offset >= p.Total {
		return p, nil
	}
	sqlText := fmt.Sprintf("SELECT %s %s ORDER BY %s LIMIT $%d OFFSET $%d", fields, from, order, len(args)+1, len(args)+2)
	rows, err := tx.QueryContext(ctx, sqlText, append(args, p.Size, offset)...)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return p, err
		}
		p.Data = append(p.Data, v)
	}
	return p, rows.Err()
}
func (s *Store) History(ctx context.Context, id string, f records.Filter) (records.Page[model.Sample], error) {
	from := "FROM sample_history WHERE collected_at >= $1 AND collected_at < $2 AND gateway_id=$3 AND device_id=$4"
	args := []any{at(f.From), at(f.To), id, f.Device}
	if len(f.Properties) > 0 {
		from += " AND property_id=ANY($5)"
		args = append(args, pq.Array(f.Properties))
	}
	return query(ctx, s, f, "property_id,collected_at,value_float32,value_float64,code", from, "collected_at,property_id", args, func(rows *sql.Rows) (model.Sample, error) {
		v := model.Sample{DeviceID: f.Device}
		var ts time.Time
		var f32 *float32
		var code *string
		err := rows.Scan(&v.PropertyID, &ts, &f32, &v.Value, &code)
		v.Timestamp = uint64(ts.UnixMilli())
		if code != nil {
			v.Code = *code
		} else if f32 != nil {
			n := float64(*f32)
			v.Value = &n
		} else {
			v.TransformType = "float64"
		}
		return v, err
	})
}
func (s *Store) StatusHistory(ctx context.Context, id string, f records.Filter) (records.Page[records.StatusRecord], error) {
	return query(ctx, s, f, "snapshot_at,version,status", "FROM status_snapshot_history WHERE snapshot_at >= $1 AND snapshot_at < $2 AND gateway_id=$3", "snapshot_at,snapshot_id", []any{at(f.From), at(f.To), id}, func(rows *sql.Rows) (records.StatusRecord, error) {
		r := records.StatusRecord{GatewayID: id}
		var ts time.Time
		var raw []byte
		err := rows.Scan(&ts, &r.Version, &raw)
		if err == nil {
			err = json.Unmarshal(raw, &r.Status)
		}
		r.Timestamp = uint64(ts.UnixMilli())
		return r, err
	})
}
func (s *Store) Events(ctx context.Context, f records.Filter) (records.Page[records.Event], error) {
	from := "FROM events WHERE occurred_at >= $1 AND occurred_at < $2"
	args := []any{at(f.From), at(f.To)}
	if f.Type != "" {
		from += " AND type=$3"
		args = append(args, f.Type)
	}
	if f.Gateway != "" {
		args = append(args, f.Gateway)
		from += fmt.Sprintf(" AND gateway_id=$%d", len(args))
	}
	return query(ctx, s, f, "event_id,type,gateway_id,device_id,property_id,occurred_at,received_at,details", from, "occurred_at,event_id", args, func(rows *sql.Rows) (records.Event, error) {
		var e records.Event
		var occurred, received time.Time
		err := rows.Scan(&e.ID, &e.Type, &e.GatewayID, &e.DeviceID, &e.PropertyID, &occurred, &received, &e.Details)
		e.OccurredAt = uint64(occurred.UnixMilli())
		e.ReceivedAt = uint64(received.UnixMilli())
		return e, err
	})
}
