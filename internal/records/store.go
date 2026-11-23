package records

import (
	"context"

	"database/sql"

	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "github.com/duckdb/duckdb-go/v2"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type Table string

const (
	History       Table = "history"
	StatusHistory Table = "status_history"
	Events        Table = "events"
)

type Policy struct {
	Retention time.Duration
	Limit     uint64
}
type tableSpec struct{ time, id, fields, schema string }

var specs = map[Table]tableSpec{
	History: {"collected_at", "(device_id,property_id,collected_at)", "device_id,property_id,collected_at,value_float32,value_float64,transform_type,code,stored_at", `
device_id VARCHAR NOT NULL, property_id VARCHAR NOT NULL,
collected_at UBIGINT NOT NULL CHECK(collected_at>0), value_float32 FLOAT, value_float64 DOUBLE,
transform_type VARCHAR NOT NULL CHECK(transform_type IN ('float32','float64')), code VARCHAR,
stored_at UBIGINT NOT NULL CHECK(stored_at>0), PRIMARY KEY(device_id,property_id,collected_at),
CHECK ((code IS NOT NULL AND code<>'' AND value_float32 IS NULL AND value_float64 IS NULL)
OR (code IS NULL AND ((transform_type='float32' AND value_float32 IS NOT NULL AND isfinite(value_float32) AND value_float64 IS NULL)
OR (transform_type='float64' AND value_float64 IS NOT NULL AND isfinite(value_float64) AND value_float32 IS NULL))))`},
	StatusHistory: {"occurred_at", "event_id", "event_id,gateway_id,occurred_at,version,status", `
event_id VARCHAR PRIMARY KEY, gateway_id VARCHAR NOT NULL, occurred_at UBIGINT NOT NULL CHECK(occurred_at>0),
version UBIGINT NOT NULL, status JSON NOT NULL`},
	Events: {"occurred_at", "event_id", "event_id,type,gateway_id,device_id,property_id,occurred_at,received_at,stored_at,details", `
event_id VARCHAR PRIMARY KEY, type VARCHAR NOT NULL,gateway_id VARCHAR,device_id VARCHAR,property_id VARCHAR,
occurred_at UBIGINT NOT NULL CHECK(occurred_at>0), received_at UBIGINT NOT NULL CHECK(received_at>0), stored_at UBIGINT NOT NULL CHECK(stored_at>0), details JSON NOT NULL`},
}

type Store struct {
	db       *sql.DB
	dir      string
	mu       sync.RWMutex
	policies map[Table]Policy
}

func Open(path string, policies map[Table]Policy) (*Store, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dir := strings.TrimSuffix(path, filepath.Ext(path)) + "-archive"
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("duckdb", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	s := &Store{db: db, dir: dir, policies: policies}
	if err = s.initialize(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) initialize() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS archive_jobs(
 archive_id VARCHAR PRIMARY KEY, source_table VARCHAR NOT NULL, file_path VARCHAR UNIQUE NOT NULL,
 state VARCHAR NOT NULL CHECK(state IN ('pending','completed')), min_time UBIGINT NOT NULL, max_time UBIGINT NOT NULL)`)
	if err != nil {
		return err
	}
	for table := range s.policies {
		spec, ok := specs[table]
		if !ok {
			return fmt.Errorf("未知记录表")
		}
		if _, err = s.db.Exec("CREATE TABLE IF NOT EXISTS " + string(table) + " (" + spec.schema + ", archive_id VARCHAR)"); err != nil {
			return err
		}
	}
	if _, ok := s.policies[History]; ok {
		if err = s.migrateHistory(); err != nil {
			return err
		}
	}
	if _, ok := s.policies[StatusHistory]; ok {
		if err = s.migrateStatus(); err != nil {
			return err
		}
	}
	ctx := context.Background()
	jobs, err := s.jobs(ctx, s.db, "state='pending'")
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if err = s.finish(ctx, j); err != nil {
			return err
		}
	}
	return s.removeOrphanArchives(ctx)
}

func (s *Store) removeOrphanArchives(ctx context.Context) error {
	registered, err := s.jobs(ctx, s.db, "1=1")
	if err != nil {
		return err
	}
	live := make(map[string]bool, len(registered))
	for _, j := range registered {
		live[filepath.Clean(j.File)] = true
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".parquet") {
			continue
		}
		for table := range s.policies {
			if strings.HasPrefix(name, string(table)+"-") {
				path := filepath.Join(s.dir, name)
				if !live[path] {
					if err := os.Remove(path); err != nil {
						return err
					}
				}
				break
			}
		}
	}
	return nil
}

func (s *Store) Close() error { return s.db.Close() }

type Filter struct {
	From       uint64
	To         uint64
	Device     string
	Properties []string
	Gateway    string
	Type       string
	Size       uint32
	Page       uint32
}

var ErrFilter = errors.New("时间范围或分页非法")

type Page[T any] struct {
	Data  []T    `json:"list"`
	Page  uint32 `json:"page"`
	Size  uint32 `json:"pageSize"`
	Total uint64 `json:"total"`
}

func query[T any](ctx context.Context, s *Store, table Table, f Filter, scan func(*sql.Rows) (T, error)) (Page[T], error) {
	page := Page[T]{Data: []T{}, Page: max(f.Page, 1), Size: f.Size}
	if f.From >= f.To || f.To > math.MaxInt64 || f.Size == 0 || f.Size > 1000 {
		return page, ErrFilter
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	spec := specs[table]
	if cutoff := retentionCutoff(s.policies[table]); cutoff > f.From {
		f.From = cutoff
	}
	if f.From >= f.To {
		return page, nil
	}
	from, err := s.source(ctx, tx, table, f.From, f.To)
	if err != nil {
		return page, err
	}
	where := []string{spec.time + " >= ?", spec.time + " < ?"}
	args := []any{f.From, f.To}
	if f.Device != "" {
		where = append(where, "device_id=?")
		args = append(args, f.Device)
	}
	if f.Gateway != "" {
		where = append(where, "gateway_id=?")
		args = append(args, f.Gateway)
	}
	if f.Type != "" {
		where = append(where, "type=?")
		args = append(args, f.Type)
	}
	if len(f.Properties) > 0 {
		where = append(where, "property_id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(f.Properties)), ",")+")")
		for _, p := range f.Properties {
			args = append(args, p)
		}
	}
	filtered := " FROM " + from + " WHERE " + strings.Join(where, " AND ")
	if err := tx.QueryRowContext(ctx, "SELECT count(*)"+filtered, args...).Scan(&page.Total); err != nil {
		return page, err
	}
	args = append(args, f.Size, uint64(page.Page-1)*uint64(f.Size))
	order := spec.time + "," + spec.id
	if table == History {
		order = spec.time + ",property_id"
	}
	selected := spec.fields
	switch table {
	case Events:
		selected = strings.ReplaceAll(selected, "details", "CAST(details AS VARCHAR)")
	case StatusHistory:
		selected = strings.ReplaceAll(selected, "status", "CAST(status AS VARCHAR)")
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+selected+filtered+" ORDER BY "+order+" LIMIT ? OFFSET ?", args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		item, e := scan(rows)
		if e != nil {
			return page, e
		}
		page.Data = append(page.Data, item)
	}
	return page, rows.Err()
}

func (s *Store) insert(ctx context.Context, table Table, items [][]any) error {
	if len(items) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	fields := specs[table].fields
	values := strings.TrimSuffix(strings.Repeat("?,", len(items[0])), ",")
	statement := "INSERT INTO " + string(table) + " (" + fields + ") VALUES(" + values + ")"
	if table == History {
		statement += " ON CONFLICT (device_id, property_id, collected_at) DO UPDATE SET value_float32=excluded.value_float32, value_float64=excluded.value_float64, transform_type=excluded.transform_type, code=excluded.code, stored_at=excluded.stored_at, archive_id=NULL"
	}
	stmt, err := tx.PrepareContext(ctx, statement)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, item := range items {
		if _, err = stmt.ExecContext(ctx, item...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func retentionCutoff(policy Policy) uint64 {
	if policy.Retention <= 0 {
		return 0
	}
	return uint64(time.Now().Add(-policy.Retention).UnixMilli())
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

type job struct {
	ID       string
	Table    Table
	File     string
	Min, Max uint64
}

func (s *Store) jobs(ctx context.Context, q queryer, where string, args ...any) ([]job, error) {
	rows, err := q.QueryContext(ctx, "SELECT archive_id,source_table,file_path,min_time,max_time FROM archive_jobs WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []job
	for rows.Next() {
		var j job
		if err = rows.Scan(&j.ID, &j.Table, &j.File, &j.Min, &j.Max); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func (s *Store) source(ctx context.Context, q queryer, t Table, from, to uint64) (string, error) {
	jobs, err := s.jobs(ctx, q, "state='completed' AND source_table=? AND max_time>=? AND min_time<?", t, from, to)
	if err != nil {
		return "", err
	}
	if len(jobs) == 0 {
		return string(t), nil
	}
	files := make([]string, len(jobs))
	for i, j := range jobs {
		files[i] = literal(j.File)
	}
	fields := specs[t].fields
	if t == History {
		// 旧归档仍可能含有同毫秒多条结果。在分页和计数前合并，近期表优先于旧归档。
		archives := "read_parquet([" + strings.Join(files, ",") + "], union_by_name=true, filename=true, file_row_number=true)"
		return "(SELECT " + fields + " FROM (SELECT " + fields + ",true AS recent,'' AS filename,0 AS file_row_number FROM history UNION ALL SELECT " + fields + ",false AS recent,filename,file_row_number FROM " + archives + ") QUALIFY row_number() OVER(PARTITION BY device_id,property_id,collected_at ORDER BY recent DESC,stored_at DESC,filename DESC,file_row_number DESC)=1) AS records", nil
	}
	if t == StatusHistory {
		// 空的类型行提供旧、新两套列名，单独查询任一代归档也能绑定查询。
		archives := "(SELECT NULL::JSON AS connection_issues,NULL::JSON AS storage_issues,NULL::JSON AS status,NULL::VARCHAR AS gateway_id WHERE false UNION ALL BY NAME SELECT * FROM read_parquet([" + strings.Join(files, ",") + "],union_by_name=true))"
		return "(SELECT " + fields + " FROM status_history UNION ALL SELECT event_id,coalesce(gateway_id,''),occurred_at,version,coalesce(status," + legacyStatusSQL + ") FROM " + archives + ") AS records", nil
	}
	return "(SELECT " + fields + " FROM " + string(t) + " UNION ALL SELECT " + fields + " FROM read_parquet([" + strings.Join(files, ",") + "])) AS records", nil
}

func (s *Store) Maintain(ctx context.Context, archiveBefore uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending, err := s.jobs(ctx, s.db, "state='pending'")
	if err != nil {
		return err
	}
	for _, j := range pending {
		if err = s.finish(ctx, j); err != nil {
			return err
		}
	}
	for table, policy := range s.policies {
		if err = s.purge(ctx, table, retentionCutoff(policy)); err != nil {
			return err
		}
		if err = s.limit(ctx, table, policy.Limit); err != nil {
			return err
		}
		for {
			j, err := s.planArchive(ctx, table, archiveBefore)
			if err != nil {
				return err
			}
			if j.ID == "" {
				break
			}
			if err = s.finish(ctx, j); err != nil {
				return err
			}
		}
	}
	return nil
}

const dayMillis = uint64(86400000)

func (s *Store) planArchive(ctx context.Context, table Table, before uint64) (job, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return job{}, err
	}
	defer tx.Rollback()
	col := specs[table].time
	var minimum sql.Null[uint64]
	if err = tx.QueryRowContext(ctx, "SELECT min("+col+") FROM "+string(table)+" WHERE archive_id IS NULL AND "+col+"<?", before).
		Scan(&minimum); err != nil || !minimum.Valid {
		return job{}, err
	}
	minTime := minimum.V
	end := min((minTime/dayMillis+1)*dayMillis, before)
	var maxTime uint64
	if err = tx.QueryRowContext(ctx, "SELECT max("+col+") FROM "+string(table)+" WHERE archive_id IS NULL AND "+col+">=? AND "+col+"<?", minTime, end).
		Scan(&maxTime); err != nil {
		return job{}, err
	}
	j := job{ID: model.ID(), Table: table, Min: minTime, Max: maxTime}
	j.File = filepath.Join(s.dir, string(table)+"-"+j.ID+".parquet")
	_, err = tx.ExecContext(ctx, "INSERT INTO archive_jobs VALUES(?,?,?,'pending',?,?)", j.ID, j.Table, j.File, j.Min, j.Max)
	if err == nil {
		_, err = tx.ExecContext(ctx, "UPDATE "+string(table)+" SET archive_id=? WHERE archive_id IS NULL AND "+col+">=? AND "+col+"<=?", j.ID, j.Min, j.Max)
	}
	if err != nil {
		return job{}, err
	}
	return j, tx.Commit()
}

func (s *Store) finish(ctx context.Context, j job) error {
	spec, ok := specs[j.Table]
	if !ok {
		return fmt.Errorf("未知归档源表")
	}
	if _, err := os.Stat(j.File); errors.Is(err, os.ErrNotExist) {
		tmp := j.File + ".tmp"
		_ = os.Remove(tmp)
		stmt := "COPY (SELECT " + spec.fields + " FROM " + string(j.Table) + " WHERE archive_id=" + literal(j.ID) + ") TO " + literal(tmp) + " (FORMAT PARQUET)"
		if _, err = s.db.ExecContext(ctx, stmt); err != nil {
			return err
		}
		f, err := os.OpenFile(tmp, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		err = f.Sync()
		_ = f.Close()
		if err != nil {
			return err
		}
		if err = os.Rename(tmp, j.File); err != nil {
			return err
		}
		dir, err := os.Open(filepath.Dir(j.File))
		if err != nil {
			return err
		}
		err = dir.Sync()
		_ = dir.Close()
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM "+string(j.Table)+" WHERE archive_id=?", j.ID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE archive_jobs SET state='completed' WHERE archive_id=?", j.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) purge(ctx context.Context, t Table, cutoff uint64) error {
	if cutoff == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	jobs, err := s.jobs(ctx, tx, "state='completed' AND source_table=? AND max_time<?", t, cutoff)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM "+string(t)+" WHERE archive_id IS NULL AND "+specs[t].time+"<?", cutoff)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if _, err = tx.ExecContext(ctx, "DELETE FROM archive_jobs WHERE archive_id=?", j.ID); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	for _, j := range jobs {
		if err = os.Remove(j.File); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// DiscardOldestDay 只回收指定类别，供容量维护和磁盘空间不足后的批次重试使用。
func (s *Store) DiscardOldestDay(ctx context.Context, t Table) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.discard(ctx, t, 0)
}

func (s *Store) limit(ctx context.Context, t Table, limit uint64) error {
	if limit == 0 {
		return nil
	}
	for {
		removed, err := s.discard(ctx, t, limit)
		if err != nil || !removed {
			return err
		}
	}
}

func (s *Store) discard(ctx context.Context, t Table, threshold uint64) (bool, error) {
	from, err := s.source(ctx, s.db, t, 0, math.MaxInt64)
	if err != nil {
		return false, err
	}
	var minimum sql.Null[uint64]
	var count uint64
	spec := specs[t]
	// pending 行仍是唯一可用副本，磁盘空间回收不得提前删除。
	selectOldest := "SELECT count(*),min(" + spec.time + ") FROM " + from + " WHERE " + spec.id +
		" NOT IN (SELECT " + spec.id + " FROM " + string(t) + " WHERE archive_id IS NOT NULL)"
	err = s.db.QueryRowContext(ctx, selectOldest).Scan(&count, &minimum)
	if err != nil || count <= threshold || !minimum.Valid {
		return false, err
	}
	return true, s.purge(ctx, t, (minimum.V/dayMillis+1)*dayMillis)
}
