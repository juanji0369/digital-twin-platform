package records

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

func TestArchiveRecoveryPaginationAndDedup(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data.duckdb")
	tables := map[Table]Policy{History: {}, StatusHistory: {}, Events: {}}
	store, err := Open(path, tables)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	at := model.Now() - 1000
	value := float64(0)
	gateway := "gateway"
	sample := model.Sample{DeviceID: "device", PropertyID: "speed", Timestamp: at, Value: &value}
	if err = store.WriteHistory(ctx, []HistoryRecord{
		{Sample: sample, Precision: "float64"},
		{Sample: sample, Precision: "float32"},
		{Sample: model.Sample{DeviceID: "device", PropertyID: "speed", Timestamp: at, Code: "TIMEOUT"}, Precision: "float64"},
	}); err != nil {
		t.Fatal(err)
	}
	e := Event{ID: "event", Type: "gateway.status", GatewayID: &gateway, OccurredAt: at, ReceivedAt: at, Details: json.RawMessage(`{"version":1}`)}
	if err = store.AppendEvent(ctx, e); err != nil {
		t.Fatal(err)
	}
	status := StatusRecord{ID: "status", GatewayID: "gateway", Timestamp: at, Version: 1, Status: RuntimeStatus{DeviceTotal: 2, Issues: []ConnectionIssue{}, Storage: StorageStatus{Config: "UNKNOWN", Collection: "OK", Log: "OK"}}}
	if err = store.WriteStatus(ctx, []StatusRecord{status}); err != nil {
		t.Fatal(err)
	}
	f := Filter{From: at - 1, To: at + 1, Size: 1, Device: "device", Properties: []string{"speed"}}
	before := readHistory(t, store, f)
	if len(before) != 1 || before[0].Sample.Code != "TIMEOUT" || before[0].Sample.Value != nil {
		t.Fatalf("unexpected history %+v", before)
	}
	pending, err := store.planArchive(ctx, History, at+1)
	if err != nil || pending.ID == "" {
		t.Fatalf("pending %+v: %v", pending, err)
	}
	if _, err = os.Stat(pending.File); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("export unexpectedly exists: %v", err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path, tables)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(pending.File); err != nil {
		t.Fatal(err)
	}
	after := readHistory(t, store, f)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("archive changed history\nbefore: %+v\nafter: %+v", before, after)
	}
	overflow := f
	overflow.Page = 4
	empty, err := store.History(ctx, overflow)
	if err != nil || len(empty.Data) != 0 || empty.Total != 1 {
		t.Fatalf("invalid page past end: %+v %v", empty, err)
	}
	if err = store.Maintain(ctx, at+1); err != nil {
		t.Fatal(err)
	}
	if err = store.AppendEvent(ctx, e); err != nil {
		t.Fatal(err)
	}
	events, err := store.Events(ctx, Filter{From: at - 1, To: at + 1, Size: 10, Gateway: gateway})
	if err != nil || len(events.Data) != 1 || events.Data[0].ID != e.ID {
		t.Fatalf("events %+v: %v", events, err)
	}
	states, err := store.StatusHistory(ctx, Filter{From: at - 1, To: at + 1, Size: 10})
	if err != nil || len(states.Data) != 1 || states.Data[0].Status.DeviceTotal != 2 || states.Data[0].Status.Storage.Config != "UNKNOWN" {
		t.Fatalf("states %+v: %v", states, err)
	}
}

func readHistory(t *testing.T, store *Store, f Filter) []HistoryRecord {
	t.Helper()
	var rows []HistoryRecord
	for i := 0; i < 5; i++ {
		page, err := store.History(context.Background(), f)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, page.Data...)
		if uint64(len(rows)) >= page.Total {
			return rows
		}
		f.Page = page.Page + 1
	}
	t.Fatal("unexpected number of pages")
	return nil
}

func TestRetentionAndCapacityCoverArchives(t *testing.T) {
	ctx := t.Context()
	store, err := Open(filepath.Join(t.TempDir(), "data.duckdb"), map[Table]Policy{History: {Retention: 7 * 24 * time.Hour, Limit: 4}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := model.Now()
	value := float64(1)
	times := []uint64{now - 8*dayMillis, now - 3*dayMillis, now - 2*dayMillis, now - dayMillis, now}
	for i, at := range times {
		if err = store.WriteHistory(ctx, []HistoryRecord{{Sample: model.Sample{
			DeviceID: "device", PropertyID: "property", Timestamp: at, Value: &value}, Precision: "float32"}}); err != nil {
			t.Fatal(err)
		}
		if i < 3 {
			j, err := store.planArchive(ctx, History, at+1)
			if err != nil {
				t.Fatal(err)
			}
			if err = store.finish(ctx, j); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = store.Maintain(ctx, now); err != nil {
		t.Fatal(err)
	}
	page, err := store.History(ctx, Filter{Device: "device", From: times[0], To: now + 1, Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Data) != 4 || page.Data[0].Sample.Timestamp != times[1] || page.Data[3].Sample.Timestamp != times[4] {
		t.Fatalf("unexpected retention result %+v", page.Data)
	}
	if err = store.WriteHistory(ctx, []HistoryRecord{{Sample: model.Sample{DeviceID: "device", PropertyID: "property", Timestamp: now + 1, Value: &value}, Precision: "float32"}}); err != nil {
		t.Fatal(err)
	}
	if err = store.Maintain(ctx, now); err != nil {
		t.Fatal(err)
	}
	page, err = store.History(ctx, Filter{Device: "device", From: times[0], To: now + 2, Size: 10})
	if err != nil || len(page.Data) != 4 || page.Data[0].Sample.Timestamp != times[2] {
		t.Fatalf("over capacity: %+v, %v", page, err)
	}

}

func TestStatusHistoryUpgradeAcrossArchivesAndRecentRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.duckdb")
	db, err := sql.Open("duckdb", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	oldFile := filepath.Join(filepath.Dir(path), "old.parquet")
	_, err = db.Exec(`CREATE TABLE status_history(event_id VARCHAR PRIMARY KEY, occurred_at UBIGINT, version UBIGINT, connection_issues JSON, storage_issues JSON, archive_id VARCHAR);
	CREATE TABLE archive_jobs(archive_id VARCHAR PRIMARY KEY, source_table VARCHAR, file_path VARCHAR, state VARCHAR, min_time UBIGINT, max_time UBIGINT);
	INSERT INTO status_history VALUES ('archived',10,4,'[]','{"configDatabase":{"status":"FILE_READ_ONLY"}}',NULL);
	COPY (SELECT * EXCLUDE (archive_id) FROM status_history) TO ` + literal(oldFile) + ` (FORMAT PARQUET);
	DELETE FROM status_history;
	INSERT INTO status_history VALUES ('recent',11,5,'[{"deviceId":"d","communicationId":"c","status":"UNKNOWN"}]','{}',NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO archive_jobs VALUES('old','status_history',?,'completed',10,10)", oldFile); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(path, map[Table]Policy{StatusHistory: {}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	fresh := StatusRecord{ID: "new", GatewayID: "g", Timestamp: 12, Version: 6, Status: RuntimeStatus{DeviceTotal: 2, ConnectionTotal: 3, PropertyTotal: 7, Issues: []ConnectionIssue{}, Storage: StorageStatus{"OK", "OK", "FILE_WRITE_ERROR"}}}
	if err = store.WriteStatus(t.Context(), []StatusRecord{fresh}); err != nil {
		t.Fatal(err)
	}
	if err = store.Maintain(t.Context(), 12); err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.Exec(`INSERT INTO status_history (event_id,gateway_id,occurred_at,version,status) VALUES ('partial','g',13,6,'{"storage":{"logFile":"0","collectionDatabase":"COLLECTION_DB_LOCKED"}}')`); err != nil {
		t.Fatal(err)
	}
	for page := uint32(1); page <= 4; page++ {
		result, err := store.StatusHistory(t.Context(), Filter{From: 1, To: 20, Page: page, Size: 1})
		if err != nil || result.Total != 4 || len(result.Data) != 1 {
			t.Fatalf("page %d: %+v, %v", page, result, err)
		}
		r := result.Data[0]
		if page == 4 {
			if r.Status.Storage != (StorageStatus{"ok", "COLLECTION_DB_LOCKED", "ok"}) {
				t.Fatalf("partial snapshot: %+v", r)
			}
			continue
		}
		if page == 3 {
			if !reflect.DeepEqual(r, fresh) {
				t.Fatalf("new snapshot: %+v", r)
			}
			continue
		}
		if r.Status.DeviceTotal != 0 || r.Status.ConnectionTotal != 0 || r.Status.PropertyTotal != 0 || r.Status.Storage.Log != "ok" || r.Status.Storage.Collection != "ok" || r.Version != uint64(page+3) || r.Timestamp != uint64(page+9) {
			t.Fatalf("legacy snapshot: %+v", r)
		}
		if page == 1 && r.Status.Storage.Config != "FILE_READ_ONLY" {
			t.Fatalf("lost storage fault: %+v", r)
		}
		if page == 2 && (len(r.Status.Issues) != 1 || r.Status.Issues[0].CommunicationID != "c") {
			t.Fatalf("lost connection issue: %+v", r)
		}
	}
}

func TestLegacySampleOverwriteIncludesArchivedValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.duckdb")
	file := filepath.Join(filepath.Dir(path), "legacy.parquet")
	db, err := sql.Open("duckdb", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE history(record_id VARCHAR,device_id VARCHAR,property_id VARCHAR,collected_at UBIGINT,value_float32 FLOAT,value_float64 DOUBLE,transform_type VARCHAR,code VARCHAR,stored_at UBIGINT,archive_id VARCHAR);
	CREATE TABLE archive_jobs(archive_id VARCHAR PRIMARY KEY,source_table VARCHAR,file_path VARCHAR,state VARCHAR,min_time UBIGINT,max_time UBIGINT);
	INSERT INTO history VALUES ('a','d','p',1,42,NULL,'float32',NULL,3,NULL),('b','d','p',1,0,NULL,'float32',NULL,3,NULL);
	COPY (SELECT * EXCLUDE (archive_id) FROM history) TO ` + literal(file) + ` (FORMAT PARQUET);
	DELETE FROM history;
	INSERT INTO history VALUES ('x','d','p',2,1,NULL,'float32',NULL,5,NULL),('y','d','p',2,NULL,NULL,'float32','TIMEOUT',5,NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO archive_jobs VALUES ('j','history',?,'completed',1,1)", file); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(path, map[Table]Policy{History: {}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	f := Filter{Device: "d", From: 0, To: 3, Size: 1}
	initial := readHistory(t, store, f)
	if len(initial) != 2 || initial[0].Sample.Value == nil || *initial[0].Sample.Value != 0 || initial[1].Sample.Code != "TIMEOUT" {
		t.Fatalf("migration: %+v", initial)
	}
	if err := store.WriteHistory(t.Context(), []HistoryRecord{{Precision: "float32", Sample: model.Sample{DeviceID: "d", PropertyID: "p", Timestamp: 1, Code: "OUT_OF_RANGE"}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Maintain(t.Context(), 3); err != nil {
		t.Fatal(err)
	}
	updated := readHistory(t, store, f)
	if len(updated) != 2 || updated[0].Sample.Code != "OUT_OF_RANGE" || updated[0].Sample.Value != nil {
		t.Fatalf("archive overwrite: %+v", updated)
	}
}
