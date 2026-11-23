package records

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type ConnectionIssue struct {
	DeviceID        string `json:"deviceId"`
	CommunicationID string `json:"communicationId"`
	Status          string `json:"status"`
}
type StorageStatus struct {
	Config     string `json:"configDatabase"`
	Collection string `json:"collectionDatabase"`
	Log        string `json:"logFile"`
}
type RuntimeStatus struct {
	DeviceTotal     uint32            `json:"deviceTotal"`
	ConnectionTotal uint32            `json:"connectionTotal"`
	PropertyTotal   uint32            `json:"propertyTotal"`
	Issues          []ConnectionIssue `json:"connectionIssues"`
	Storage         StorageStatus     `json:"storage"`
}
type StatusRecord struct {
	ID        string        `json:"-"`
	GatewayID string        `json:"gatewayId"`
	Timestamp uint64        `json:"timestamp"`
	Version   uint64        `json:"version"`
	Status    RuntimeStatus `json:"status"`
}

func SnapshotRecord(gateway string, s model.Snapshot) StatusRecord {
	issues := make([]ConnectionIssue, 0, len(s.Status.ConnectionIssues))
	for _, i := range s.Status.ConnectionIssues {
		issues = append(issues, ConnectionIssue{i.DeviceID, i.CommunicationID, i.Status})
	}
	return StatusRecord{GatewayID: gateway, Timestamp: s.Timestamp, Version: s.Version, Status: RuntimeStatus{DeviceTotal: s.Status.DeviceTotal, ConnectionTotal: s.Status.ConnectionTotal, PropertyTotal: s.Status.PropertyTotal, Issues: issues, Storage: StorageStatus{s.Status.Storage.Config.Status, s.Status.Storage.Collection.Status, s.Status.Storage.Log.Status}}}
}

func (s *Store) WriteStatus(ctx context.Context, batch []StatusRecord) error {
	items := make([][]any, 0, len(batch))
	for _, r := range batch {
		raw, err := json.Marshal(r.Status)
		if err != nil {
			return err
		}
		items = append(items, []any{r.ID, r.GatewayID, r.Timestamp, r.Version, string(raw)})
	}
	return s.insert(ctx, StatusHistory, items)
}
func (s *Store) StatusHistory(ctx context.Context, f Filter) (Page[StatusRecord], error) {
	return query(ctx, s, StatusHistory, f, func(rows *sql.Rows) (StatusRecord, error) {
		var r StatusRecord
		var raw string
		err := rows.Scan(&r.ID, &r.GatewayID, &r.Timestamp, &r.Version, &raw)
		if err == nil {
			r.Status.Issues = []ConnectionIssue{}
			err = json.Unmarshal([]byte(raw), &r.Status)
			storage := &r.Status.Storage
			for _, code := range []*string{&storage.Config, &storage.Collection, &storage.Log} {
				// 兼容缺项的快照和早期迁移写入的占位字符串。
				if *code == "" || *code == "0" {
					*code = "ok"
				}
			}
		}
		return r, err
	})
}

// 旧表只记录异常存储项；缺失的存储状态补 ok，计数补 0。
const legacyStatusSQL = `json_object('deviceTotal',0,'propertyTotal',0,'connectionTotal',0,
 'connectionIssues', coalesce(nullif(connection_issues::VARCHAR,'null')::JSON,'[]'::JSON),
 'storage',json_object('configDatabase',coalesce(json_extract_string(storage_issues,'$.configDatabase.status'),'ok'),
 'collectionDatabase',coalesce(json_extract_string(storage_issues,'$.collectionDatabase.status'),'ok'),'logFile','ok'))`

func (s *Store) migrateStatus() error {
	var legacy bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_name='status_history' AND column_name='connection_issues')").Scan(&legacy); err != nil || !legacy {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec("CREATE TABLE status_history_upgrade (" + specs[StatusHistory].schema + ",archive_id VARCHAR)")
	if err == nil {
		_, err = tx.Exec("INSERT INTO status_history_upgrade SELECT event_id,'',occurred_at,version," + legacyStatusSQL + ",archive_id FROM status_history")
	}
	if err == nil {
		_, err = tx.Exec("DROP TABLE status_history; ALTER TABLE status_history_upgrade RENAME TO status_history")
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
