package infrastructure

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/sqlite"
)

type Repository struct {
	db    *sql.DB
	write sync.Mutex
}

func Open(path string, gateways []string) (*Repository, error) {
	db, err := sqlite.Open(path)
	if err != nil {
		return nil, err
	}
	tx, err := db.Begin()
	if err != nil {
		db.Close()
		return nil, err
	}
	defer tx.Rollback()
	// 在同一事务内识别旧表并暂移旧数据，新表支持按网关区分通信配置 ID。
	var legacy bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('communications') WHERE name='id') AND NOT EXISTS(SELECT 1 FROM pragma_table_info('communications') WHERE name='gateway_id')`).Scan(&legacy)
	if err == nil && legacy {
		_, err = tx.Exec(`ALTER TABLE properties RENAME TO legacy_properties; ALTER TABLE communications RENAME TO legacy_communications; DROP INDEX IF EXISTS properties_version; DROP INDEX IF EXISTS properties_communication;`)
	}
	if err == nil {
		_, err = tx.Exec(`
CREATE TABLE IF NOT EXISTS gateways (
 id TEXT PRIMARY KEY NOT NULL, name TEXT, token_digest BLOB, version INTEGER NOT NULL DEFAULT 0 CHECK(version >= 0),
 report_interval INTEGER NOT NULL DEFAULT 1000 CHECK(report_interval > 0));

CREATE TABLE IF NOT EXISTS gateway_drafts (
 gateway_id TEXT PRIMARY KEY NOT NULL REFERENCES gateways(id), config TEXT NOT NULL CHECK(json_valid(config)));
CREATE TABLE IF NOT EXISTS devices (
 id TEXT PRIMARY KEY NOT NULL, gateway_id TEXT NOT NULL REFERENCES gateways(id),
 version INTEGER NOT NULL CHECK(version >= 0), remark TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS devices_version ON devices(gateway_id,version);
CREATE UNIQUE INDEX IF NOT EXISTS devices_gateway_id ON devices(gateway_id,id);
CREATE TABLE IF NOT EXISTS communications (
 gateway_id TEXT NOT NULL, id TEXT NOT NULL, device_id TEXT NOT NULL,
 protocol TEXT NOT NULL, config TEXT NOT NULL CHECK(json_valid(config)), UNIQUE(device_id,id), PRIMARY KEY(gateway_id,id), FOREIGN KEY(gateway_id,device_id) REFERENCES devices(gateway_id,id));
CREATE TABLE IF NOT EXISTS properties (
 device_id TEXT NOT NULL, id TEXT NOT NULL, communication_id TEXT NOT NULL,
 version INTEGER NOT NULL CHECK(version >= 0), remark TEXT NOT NULL, unit TEXT NOT NULL,
 sampling_interval INTEGER CHECK(sampling_interval > 0), transform_type TEXT NOT NULL CHECK(transform_type IN ('float32','float64')),
 store_history INTEGER NOT NULL DEFAULT 1 CHECK(store_history IN (0,1)), config TEXT NOT NULL CHECK(json_valid(config)),
 PRIMARY KEY(device_id,id), FOREIGN KEY(device_id,communication_id) REFERENCES communications(device_id,id));
CREATE INDEX IF NOT EXISTS properties_version ON properties(device_id,version);
CREATE INDEX IF NOT EXISTS properties_communication ON properties(device_id,communication_id);`)
	}
	// 先恢复通信配置，再恢复引用它们的功能，最后删除旧表。
	if err == nil && legacy {
		_, err = tx.Exec(`INSERT INTO communications SELECT d.gateway_id,c.id,c.device_id,c.protocol,c.config FROM legacy_communications c JOIN devices d ON c.device_id=d.id; INSERT INTO properties SELECT * FROM legacy_properties; DROP TABLE legacy_properties; DROP TABLE legacy_communications;`)
	}
	if err == nil {
		// 旧库可能把名称和凭据保存在独立登记表里，升级时将它们并入网关表。
		var upgrade bool
		err = tx.QueryRow("SELECT NOT EXISTS(SELECT 1 FROM pragma_table_info('gateways') WHERE name='token_digest')").Scan(&upgrade)
		if err == nil && upgrade {
			_, err = tx.Exec(`ALTER TABLE gateways ADD COLUMN name TEXT; ALTER TABLE gateways ADD COLUMN token_digest BLOB`)
			if err == nil {
				var registry bool
				err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='gateway_registry')").Scan(&registry)
				if err == nil && registry {
					_, err = tx.Exec(`UPDATE gateways SET (name,token_digest)=(SELECT name,token_digest FROM gateway_registry WHERE gateway_id=gateways.id);
					DROP TABLE gateway_registry;`)
				}
			}
		}
	}
	if err == nil {
		err = migrateDisplayScale(tx)
	}
	for _, id := range gateways {
		if err != nil {
			break
		}
		_, err = tx.Exec("INSERT OR IGNORE INTO gateways(id) VALUES(?)", id)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		tx.Rollback()
		_ = db.Close()
		return nil, err
	}
	return &Repository{db: db}, nil
}

func migrateDisplayScale(tx *sql.Tx) error {
	const addColumn = "ALTER TABLE properties ADD COLUMN display_scale REAL NOT NULL DEFAULT 1 CHECK(display_scale BETWEEN 0 AND 1.7976931348623157e308)"
	var hasScale, oldLimit bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('properties') WHERE name='display_scale'),
		instr(sql,'3.4028234663852886e38') > 0 FROM sqlite_schema WHERE name='properties' AND type='table'`).Scan(&hasScale, &oldLimit)
	if err != nil {
		return err
	}
	switch {
	case !hasScale:
		_, err = tx.Exec(addColumn)
	case oldLimit:
		// SQLite 无法直接替换列约束。事务内复制已有乘数，保留原先实际保存的值。
		_, err = tx.Exec("ALTER TABLE properties RENAME COLUMN display_scale TO old_scale; " + addColumn + "; UPDATE properties SET display_scale=old_scale; ALTER TABLE properties DROP COLUMN old_scale")
	}
	return err
}

func (r *Repository) Close() error { return r.db.Close() }

func (r *Repository) Current(ctx context.Context, id string) (domain.View, domain.ConfigurationObjectsByID, error) {
	// 在一个只读事务内组装发布配置和版本索引，避免多次查询跨到两次不同的发布。
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return domain.View{}, domain.ConfigurationObjectsByID{}, err
	}
	defer tx.Rollback()
	return current(ctx, tx, id)
}

func current(ctx context.Context, tx *sql.Tx, id string) (domain.View, domain.ConfigurationObjectsByID, error) {
	view := domain.View{Config: model.Configuration{GatewayID: id, Devices: []model.Device{}}}
	objectsByID := domain.NewConfigurationObjectsByID()
	if err := tx.QueryRowContext(ctx, "SELECT version,report_interval,COALESCE(name,id) FROM gateways WHERE id=?", id).
		Scan(&view.Version, &view.Config.ReportInterval, &view.Config.Name); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = domain.ErrGatewayNotFound
		}
		return view, objectsByID, err
	}
	drows, err := tx.QueryContext(ctx, "SELECT id,version,remark FROM devices WHERE gateway_id=? ORDER BY id", id)
	if err != nil {
		return view, objectsByID, err
	}
	defer drows.Close()
	// 先记下每台设备在切片中的位置，后面读出连接和功能时，就能按归属逐层装回配置树。
	devices := map[string]int{}
	for drows.Next() {
		d := model.Device{GatewayID: id, Communication: []model.Communication{}}
		var version uint64
		if err = drows.Scan(&d.ID, &version, &d.Remark); err != nil {
			return view, objectsByID, err
		}
		devices[d.ID] = len(view.Config.Devices)
		view.Config.Devices = append(view.Config.Devices, d)
		objectsByID.Devices[d.ID] = domain.DeviceEntry{Device: d, Version: version}
	}
	if err = drows.Err(); err != nil {
		return view, objectsByID, err
	}
	crows, err := tx.QueryContext(ctx, "SELECT c.id,c.device_id,c.protocol,c.config FROM communications c JOIN devices d ON d.id=c.device_id WHERE d.gateway_id=? ORDER BY c.id", id)
	if err != nil {
		return view, objectsByID, err
	}
	defer crows.Close()
	comms := map[string]int{}
	for crows.Next() {
		c := model.Communication{Properties: []model.Property{}}
		var device, raw string
		if err = crows.Scan(&c.ID, &device, &c.Protocol, &raw); err != nil {
			return view, objectsByID, err
		}
		c.Config = json.RawMessage(raw)
		d := &view.Config.Devices[devices[device]]
		comms[c.ID] = len(d.Communication)
		d.Communication = append(d.Communication, c)
		objectsByID.Communications[c.ID] = domain.CommunicationEntry{Config: c, DeviceID: device}
	}
	if err = crows.Err(); err != nil {
		return view, objectsByID, err
	}
	prows, err := tx.QueryContext(ctx, `SELECT p.device_id,p.id,p.communication_id,p.version,p.remark,p.unit,p.display_scale,p.sampling_interval,
 p.transform_type,p.store_history,p.config FROM properties p JOIN devices d ON d.id=p.device_id WHERE d.gateway_id=? ORDER BY p.id`, id)
	if err != nil {
		return view, objectsByID, err
	}
	defer prows.Close()
	// 按设备和通信配置把功能挂回树中，同时保存它的版本，供增量同步使用。
	for prows.Next() {
		var p model.Property
		var device, comm, raw string
		var version uint64
		var store bool
		if err = prows.Scan(&device, &p.ID, &comm, &version, &p.Remark, &p.Unit, &p.DisplayScale, &p.SamplingInterval, &p.TransformType, &store, &raw); err != nil {
			return view, objectsByID, err
		}
		p.Config = json.RawMessage(raw)
		p.StoreHistory = &store
		c := &view.Config.Devices[devices[device]].Communication[comms[comm]]
		c.Properties = append(c.Properties, p)
		objectsByID.Properties[model.Key{Device: device, Property: p.ID}] = domain.PropertyEntry{Property: p, CommunicationID: comm, Version: version}
	}
	return view, objectsByID, prows.Err()
}

func (r *Repository) Draft(ctx context.Context, id string) (domain.View, bool, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return domain.View{}, false, err
	}
	defer tx.Rollback()
	var raw string
	var view domain.View
	err = tx.QueryRowContext(ctx, "SELECT g.version,COALESCE(g.name,g.id),d.config FROM gateway_drafts d JOIN gateways g ON g.id=d.gateway_id WHERE g.id=?", id).Scan(&view.Version, &view.Config.Name, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		// 找不到草稿时，在同一次读取中取出已发布配置，让编辑器从当前版本开始编辑。
		view, _, err = current(ctx, tx, id)
		return view, false, err
	}
	if err != nil {
		return view, false, err
	}
	return view, true, json.Unmarshal([]byte(raw), &view.Config)
}

func (r *Repository) SaveDraft(ctx context.Context, id string, c model.Configuration) (domain.View, error) {
	r.write.Lock()
	defer r.write.Unlock()
	view := domain.View{Config: c}
	if err := domain.Normalize(id, &view.Config, true); err != nil {
		return view, fmt.Errorf("%w：%v", domain.ErrInvalid, err)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return view, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, "SELECT version FROM gateways WHERE id=?", id).Scan(&view.Version); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = domain.ErrGatewayNotFound
		}
		return view, err
	}
	if err = ownership(ctx, tx, id, domain.CollectConfigurationObjectsByID(view.Config)); err != nil {
		return view, err
	}
	raw, err := json.Marshal(view.Config)
	if err != nil {
		return view, err
	}
	// 草稿按网关整份保存。再次保存覆盖上次的编辑内容，发布前采集仍使用原配置。
	_, err = tx.ExecContext(ctx, "INSERT INTO gateway_drafts VALUES(?,?) ON CONFLICT(gateway_id) DO UPDATE SET config=excluded.config", id, string(raw))
	if err != nil {
		return view, err
	}
	return view, tx.Commit()
}

func (r *Repository) DiscardDraft(ctx context.Context, id string) (domain.View, bool, error) {
	r.write.Lock()
	defer r.write.Unlock()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.View{}, false, err
	}
	defer tx.Rollback()

	// 返回同一事务中的已发布配置，供编辑器建立新的基线。
	view, _, err := current(ctx, tx, id)
	if err != nil {
		return view, false, err
	}
	deleted, err := tx.ExecContext(ctx, "DELETE FROM gateway_drafts WHERE gateway_id=?", id)
	if err != nil {
		return view, false, err
	}
	count, err := deleted.RowsAffected()
	if err != nil {
		return view, false, err
	}
	return view, count > 0, tx.Commit()
}

func ownership(ctx context.Context, tx *sql.Tx, id string, objectsByID domain.ConfigurationObjectsByID) error {
	// 检查候选配置是否引用了已归属其他网关的设备，或同网关中已归属其他设备的通信配置。
	for device := range objectsByID.Devices {
		if err := checkOwner(ctx, tx, id, "SELECT gateway_id FROM devices WHERE id=?", device); err != nil {
			return err
		}
	}
	for comm, c := range objectsByID.Communications {
		if err := checkOwner(ctx, tx, c.DeviceID, "SELECT device_id FROM communications WHERE id=? AND gateway_id=?", comm, id); err != nil {
			return err
		}
	}
	return nil
}

func checkOwner(ctx context.Context, tx *sql.Tx, expected, query string, ids ...any) error {
	var actual string
	err := tx.QueryRowContext(ctx, query, ids...).Scan(&actual)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil && actual != expected {
		return fmt.Errorf("%w：标识 %q 已归属其他对象", domain.ErrInvalid, ids[0])
	}
	return err
}

func (r *Repository) Publish(ctx context.Context, id string) (domain.View, bool, bool, error) {
	r.write.Lock()
	defer r.write.Unlock()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.View{}, false, false, err
	}
	defer tx.Rollback()
	old, previous, err := current(ctx, tx, id)
	if err != nil {
		return old, false, false, err
	}
	var raw string
	if err = tx.QueryRowContext(ctx, "SELECT config FROM gateway_drafts WHERE gateway_id=?", id).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = domain.ErrNoDraft
		}
		return old, false, false, err
	}
	// 早期保存的草稿没有 name 字段，载入时继承当时的登记名。
	c := model.Configuration{Name: old.Config.Name}
	if err = json.Unmarshal([]byte(raw), &c); err != nil {
		return old, false, false, err
	}
	c.Name = strings.TrimSpace(c.Name)
	if len([]rune(c.Name)) == 0 || len([]rune(c.Name)) > 100 {
		return old, false, false, fmt.Errorf("%w：网关名称需要 1 至 100 个字符", domain.ErrInvalid)
	}
	if err = domain.Normalize(id, &c, false); err == nil {
		err = domain.Validate(c)
	}
	if err != nil {
		return old, false, false, fmt.Errorf("%w：%v", domain.ErrInvalid, err)
	}
	// 以当前发布配置为基准计算变化。改名会更新网关登记名称，采集版本由采集参数的变化决定。
	change := domain.Compare(old, previous, c)
	if old.Config.Name != c.Name {
		change.Changed = true
		if _, err = tx.ExecContext(ctx, "UPDATE gateways SET name=? WHERE id=?", c.Name, id); err != nil {
			return old, false, false, err
		}
	}
	published := old
	if change.Changed {
		if err = ownership(ctx, tx, id, change.Objects); err != nil {
			return old, false, false, err
		}
		if err = writeChange(ctx, tx, id, c.ReportInterval, old, previous, change); err != nil {
			return old, false, false, err
		}
		// 读回事务内实际发布值，避免默认值和省略写法造成伪变更。
		published, _, err = current(ctx, tx, id)
		if err != nil {
			return old, false, false, err
		}
		published.Changes, err = domain.ChangedPaths(old.Config, published.Config)
		if err != nil {
			return old, false, false, err
		}
	}
	// 草稿与发布配置相同时也要清除草稿。删除失败会回滚本次发布，原草稿仍可重试。
	if _, err = tx.ExecContext(ctx, "DELETE FROM gateway_drafts WHERE gateway_id=?", id); err != nil {
		return old, false, false, err
	}
	if err = tx.Commit(); err != nil {
		return old, false, false, err
	}
	return published, change.Changed, published.Version != old.Version, nil
}

func writeChange(ctx context.Context, tx *sql.Tx, id string, interval uint32, old domain.View, previous domain.ConfigurationObjectsByID, change domain.Change) error {
	next := change.Objects
	exec := func(query string, args ...any) error { _, err := tx.ExecContext(ctx, query, args...); return err }
	// 先插入新归属、再迁移功能，最后删除旧归属，保证复合外键始终成立。
	for id, d := range next.Devices {
		if p, ok := previous.Devices[id]; ok && p.Version == d.Version && p.Device.Remark == d.Device.Remark {
			continue
		}
		if err := exec(`INSERT INTO devices VALUES(?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET version=excluded.version,remark=excluded.remark`, id, d.Device.GatewayID, d.Version, d.Device.Remark); err != nil {
			return err
		}
	}
	for id, c := range next.Communications {
		if p, ok := previous.Communications[id]; ok && model.SameConnection(p.Config, c.Config) {
			continue
		}
		if err := exec(`INSERT INTO communications (gateway_id,id,device_id,protocol,config) VALUES(?,?,?,?,?)
 ON CONFLICT(gateway_id,id) DO UPDATE SET protocol=excluded.protocol,config=excluded.config`, next.Devices[c.DeviceID].Device.GatewayID, id, c.DeviceID, c.Config.Protocol, string(c.Config.Config)); err != nil {
			return err
		}
	}
	// 有变化才写功能行。保留既有功能的 ID，可以更新采集参数或把同一功能迁移到新连接。
	for key, p := range next.Properties {
		v := p.Property
		if before, ok := previous.Properties[key]; ok && before.Version == p.Version && before.Property.Remark == v.Remark && before.Property.Unit == v.Unit && before.Property.Scale() == v.Scale() {
			continue
		}
		kind := v.TransformType
		if kind == "" {
			kind = "float32"
		}
		if err := exec(`INSERT INTO properties (device_id,id,communication_id,version,remark,unit,sampling_interval,transform_type,store_history,config,display_scale) VALUES(?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(device_id,id) DO UPDATE SET communication_id=excluded.communication_id,version=excluded.version,
 display_scale=excluded.display_scale,remark=excluded.remark,unit=excluded.unit,sampling_interval=excluded.sampling_interval,transform_type=excluded.transform_type,
 store_history=excluded.store_history,config=excluded.config`, key.Device, key.Property, p.CommunicationID, p.Version, v.Remark, v.Unit, v.SamplingInterval, kind, v.History(), string(v.Config), v.Scale()); err != nil {
			return err
		}
	}
	// 先清理被移除的功能，再删关联通信和设备，避免删除仍被引用的对象。
	for k := range previous.Properties {
		if _, ok := next.Properties[k]; !ok {
			if err := exec("DELETE FROM properties WHERE device_id=? AND id=?", k.Device, k.Property); err != nil {
				return err
			}
		}
	}
	for k := range previous.Communications {
		if _, ok := next.Communications[k]; !ok {
			if err := exec("DELETE FROM communications WHERE gateway_id=? AND id=?", id, k); err != nil {
				return err
			}
		}
	}
	for k := range previous.Devices {
		if _, ok := next.Devices[k]; !ok {
			if err := exec("DELETE FROM devices WHERE id=?", k); err != nil {
				return err
			}
		}
	}
	if change.Version != old.Version {
		return exec("UPDATE gateways SET version=?,report_interval=? WHERE id=?", change.Version, interval, id)
	}
	return nil
}
