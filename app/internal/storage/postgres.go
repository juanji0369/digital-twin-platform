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

func Open(ctx context.Context, url string, days, limit uint64, timeout time.Duration) (*Store, error) {
	if url == "" {
		return nil, fmt.Errorf("需要 APP_DATABASE_URL")
	}
	db, err := openDatabase(url, timeout)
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

func (s *Store) AppendEvents(ctx context.Context, events []records.Event) error {
	if len(events) == 0 {
		return nil
	}
	ids, kinds, details := make([]string, len(events)), make([]string, len(events)), make([]string, len(events))
	gateways, devices, properties := make([]*string, len(events)), make([]*string, len(events)), make([]*string, len(events))
	occurred, received := make([]time.Time, len(events)), make([]time.Time, len(events))
	for i, e := range events {
		ids[i], kinds[i], details[i] = e.ID, e.Type, string(e.Details)
		gateways[i], devices[i], properties[i] = e.GatewayID, e.DeviceID, e.PropertyID
		occurred[i], received[i] = at(e.OccurredAt), at(e.ReceivedAt)
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO events(event_id,type,gateway_id,device_id,property_id,occurred_at,received_at,details)
 SELECT * FROM unnest($1::text[],$2::text[],$3::text[],$4::text[],$5::text[],$6::timestamptz[],$7::timestamptz[],$8::jsonb[])
 ON CONFLICT DO NOTHING`, pq.Array(ids), pq.Array(kinds), pq.Array(gateways), pq.Array(devices), pq.Array(properties), pq.Array(occurred), pq.Array(received), pq.Array(details))
	return err
}

type SampleHistoryBatch struct {
	GatewayID string
	Version   uint64
	Samples   []model.Sample
}

func (s *Store) WriteSamples(ctx context.Context, batches []SampleHistoryBatch) error {
	count := 0
	for _, batch := range batches {
		count += len(batch.Samples)
	}
	if count == 0 {
		return nil
	}
	gateways, devices, properties := make([]string, count), make([]string, count), make([]string, count)
	versions := make([]uint64, count)
	times := make([]time.Time, count)
	low, high, codes := make([]*float32, count), make([]*float64, count), make([]*string, count)
	i := 0
	for _, batch := range batches {
		for _, p := range batch.Samples {
			gateways[i], versions[i] = batch.GatewayID, batch.Version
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
			i++
		}
	}
	// 同一写入切片可能包含实时和补传的同一条样点。按接收顺序保留最后一条，避免同一条 SQL 重复更新同一个键。
	_, err := s.DB.ExecContext(ctx, `INSERT INTO sample_history(gateway_id,version,device_id,property_id,collected_at,value_float32,value_float64,code)
 SELECT DISTINCT ON (gateway_id,device_id,collected_at,property_id)
 gateway_id,version,device_id,property_id,collected_at,value_float32,value_float64,code
 FROM unnest($1::text[],$2::bigint[],$3::text[],$4::text[],$5::timestamptz[],$6::real[],$7::double precision[],$8::text[])
 WITH ORDINALITY AS s(gateway_id,version,device_id,property_id,collected_at,value_float32,value_float64,code,position)
 ORDER BY gateway_id,device_id,collected_at,property_id,position DESC
 ON CONFLICT(gateway_id,device_id,collected_at,property_id) DO UPDATE SET version=excluded.version,
 value_float32=excluded.value_float32,value_float64=excluded.value_float64,code=excluded.code`,
		pq.Array(gateways), pq.Array(versions), pq.Array(devices), pq.Array(properties), pq.Array(times), pq.Array(low), pq.Array(high), pq.Array(codes))
	return err
}

func (s *Store) WriteSnapshots(ctx context.Context, snapshots []records.StatusRecord) error {
	if len(snapshots) == 0 {
		return nil
	}
	gateways, statuses := make([]string, len(snapshots)), make([]string, len(snapshots))
	times, versions := make([]time.Time, len(snapshots)), make([]uint64, len(snapshots))
	for i, r := range snapshots {
		raw, err := json.Marshal(r.Status)
		if err != nil {
			return err
		}
		gateways[i], times[i], versions[i], statuses[i] = r.GatewayID, at(r.Timestamp), r.Version, string(raw)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 各事务按相同顺序锁定网关，后续查询能看到先提交的快照。
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(lock_id) FROM (
 SELECT DISTINCT hashtextextended(gateway_id,0) AS lock_id FROM unnest($1::text[]) AS g(gateway_id) ORDER BY lock_id
 ) AS locks`, pq.Array(gateways)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO status_snapshot_history(gateway_id,snapshot_at,version,status)
 SELECT s.gateway_id,s.snapshot_at,s.version,s.status FROM (
 SELECT gateway_id,snapshot_at,version,status,min(position) AS position
 FROM unnest($1::text[],$2::timestamptz[],$3::bigint[],$4::jsonb[])
 WITH ORDINALITY AS b(gateway_id,snapshot_at,version,status,position)
 GROUP BY gateway_id,snapshot_at,version,status
 ) AS s WHERE NOT EXISTS(
 SELECT FROM status_snapshot_history h WHERE h.gateway_id=s.gateway_id AND h.snapshot_at=s.snapshot_at AND h.version=s.version AND h.status=s.status
 ) ORDER BY s.position`, pq.Array(gateways), pq.Array(times), pq.Array(versions), pq.Array(statuses))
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
