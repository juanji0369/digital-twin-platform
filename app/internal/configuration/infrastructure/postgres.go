package infrastructure

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type Repository struct{ db *sql.DB }

func New(db *sql.DB) (*Repository, error) {
	if _, err := db.Exec(configurationSchema); err != nil {
		return nil, err
	}
	return &Repository{db: db}, nil
}

func (r *Repository) Current(ctx context.Context, id string) (domain.View, domain.ConfigurationObjectsByID, error) {
	// 在一个只读事务内组装发布配置和版本索引，避免多次查询跨到两次不同的发布。
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return domain.View{}, domain.ConfigurationObjectsByID{}, err
	}
	defer tx.Rollback()
	return current(ctx, tx, id)
}

func current(ctx context.Context, tx *sql.Tx, id string) (domain.View, domain.ConfigurationObjectsByID, error) {
	view := domain.View{Config: model.Configuration{GatewayID: id, Devices: []model.Device{}}}
	objectsByID := domain.NewConfigurationObjectsByID()
	if err := tx.QueryRowContext(ctx, "SELECT version,report_interval,COALESCE(name,id) FROM gateways WHERE id=$1", id).
		Scan(&view.Version, &view.Config.ReportInterval, &view.Config.Name); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = domain.ErrGatewayNotFound
		}
		return view, objectsByID, err
	}
	drows, err := tx.QueryContext(ctx, "SELECT id,version,remark FROM devices WHERE gateway_id=$1 ORDER BY id", id)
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
	crows, err := tx.QueryContext(ctx, "SELECT c.id,c.device_id,c.protocol,c.config,c.version FROM communications c JOIN devices d ON d.id=c.device_id WHERE d.gateway_id=$1 ORDER BY c.id", id)
	if err != nil {
		return view, objectsByID, err
	}
	defer crows.Close()
	comms := map[string]int{}
	for crows.Next() {
		var c model.Communication
		var version uint64
		var device, raw string
		if err = crows.Scan(&c.ID, &device, &c.Protocol, &raw, &version); err != nil {
			return view, objectsByID, err
		}
		c.Config = json.RawMessage(raw)
		d := &view.Config.Devices[devices[device]]
		comms[c.ID] = len(d.Communication)
		d.Communication = append(d.Communication, c)
		objectsByID.Communications[c.ID] = domain.CommunicationEntry{Config: c, DeviceID: device, Version: version}
	}
	if err = crows.Err(); err != nil {
		return view, objectsByID, err
	}
	requestRows, err := tx.QueryContext(ctx, `SELECT r.device_id,r.communication_id,r.id,r.version,r.sampling_interval,r.config FROM collection_requests r JOIN devices d ON r.device_id=d.id WHERE d.gateway_id=$1 ORDER BY r.id`, id)
	if err != nil {
		return view, objectsByID, err
	}
	defer requestRows.Close()
	requests := map[domain.RequestKey]int{}
	for requestRows.Next() {
		var device, comm, raw string
		var v uint64
		var r model.CollectionRequest
		if err = requestRows.Scan(&device, &comm, &r.ID, &v, &r.SamplingInterval, &raw); err != nil {
			return view, objectsByID, err
		}
		r.Config = json.RawMessage(raw)
		c := &view.Config.Devices[devices[device]].Communication[comms[comm]]
		key := domain.RequestKey{CommunicationID: comm, RequestID: r.ID}
		requests[key] = len(c.Requests)
		c.Requests = append(c.Requests, r)
		objectsByID.Requests[key] = domain.RequestEntry{Request: r, Version: v}
	}
	if err = requestRows.Err(); err != nil {
		return view, objectsByID, err
	}
	prows, err := tx.QueryContext(ctx, `SELECT p.* FROM (
 SELECT device_id,id,communication_id,request_id,0 AS version,remark,unit,display_scale,transform_type,store_history,report_all_samples,priority_report,config FROM request_properties
 UNION ALL SELECT device_id,id,communication_id,'',version,remark,unit,display_scale,transform_type,store_history,report_all_samples,priority_report,config FROM collection_subscriptions
 ) p JOIN devices d ON p.device_id=d.id WHERE d.gateway_id=$1 ORDER BY p.id`, id)
	if err != nil {
		return view, objectsByID, err
	}
	defer prows.Close()
	for prows.Next() {
		var p model.Property
		var device, comm, request, raw string
		var v uint64
		if err = prows.Scan(&device, &p.ID, &comm, &request, &v, &p.Remark, &p.Unit, &p.DisplayScale, &p.TransformType, &p.StoreHistory, &p.ReportAllSamples, &p.PriorityReport, &raw); err != nil {
			return view, objectsByID, err
		}
		p.Config = json.RawMessage(raw)
		c := &view.Config.Devices[devices[device]].Communication[comms[comm]]
		if request == "" {
			c.Subscriptions = append(c.Subscriptions, p)
		} else {
			r := &c.Requests[requests[domain.RequestKey{CommunicationID: comm, RequestID: request}]]
			r.Properties = append(r.Properties, p)
		}
		objectsByID.Properties[model.Key{Device: device, Property: p.ID}] = domain.PropertyEntry{Property: p, CommunicationID: comm, RequestID: request, Version: v}
	}
	return view, objectsByID, prows.Err()
}

func (r *Repository) Draft(ctx context.Context, id string) (domain.View, bool, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return domain.View{}, false, err
	}
	defer tx.Rollback()
	var raw string
	var view domain.View
	err = tx.QueryRowContext(ctx, "SELECT g.version,d.config FROM gateway_drafts d JOIN gateways g ON g.id=d.gateway_id WHERE g.id=$1", id).Scan(&view.Version, &raw)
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
	view := domain.View{Config: c}
	if err := domain.Normalize(id, &view.Config, true); err != nil {
		return view, fmt.Errorf("%w：%v", domain.ErrInvalid, err)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return view, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, "SELECT version FROM gateways WHERE id=$1 FOR UPDATE", id).Scan(&view.Version); err != nil {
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
	_, err = tx.ExecContext(ctx, "INSERT INTO gateway_drafts VALUES($1,$2) ON CONFLICT(gateway_id) DO UPDATE SET config=excluded.config", id, string(raw))
	if err != nil {
		return view, err
	}
	return view, tx.Commit()
}

func (r *Repository) DiscardDraft(ctx context.Context, id string) (domain.View, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.View{}, false, err
	}
	defer tx.Rollback()

	if _, err = tx.ExecContext(ctx, "SELECT id FROM gateways WHERE id=$1 FOR UPDATE", id); err != nil {
		return domain.View{}, false, err
	}
	// 返回同一事务中的已发布配置，供编辑器建立新的基线。
	view, _, err := current(ctx, tx, id)
	if err != nil {
		return view, false, err
	}
	deleted, err := tx.ExecContext(ctx, "DELETE FROM gateway_drafts WHERE gateway_id=$1", id)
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
		if err := checkOwner(ctx, tx, id, "SELECT gateway_id FROM devices WHERE id=$1", device); err != nil {
			return err
		}
	}
	for comm, c := range objectsByID.Communications {
		if err := checkOwner(ctx, tx, c.DeviceID, "SELECT device_id FROM communications WHERE id=$1 AND gateway_id=$2", comm, id); err != nil {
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
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.View{}, false, false, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT id FROM gateways WHERE id=$1 FOR UPDATE", id); err != nil {
		return domain.View{}, false, false, err
	}
	old, previous, err := current(ctx, tx, id)
	if err != nil {
		return old, false, false, err
	}
	var raw string
	if err = tx.QueryRowContext(ctx, "SELECT config FROM gateway_drafts WHERE gateway_id=$1", id).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = domain.ErrNoDraft
		}
		return old, false, false, err
	}
	var c model.Configuration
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
		if _, err = tx.ExecContext(ctx, "UPDATE gateways SET name=$1 WHERE id=$2", c.Name, id); err != nil {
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
	if _, err = tx.ExecContext(ctx, "DELETE FROM gateway_drafts WHERE gateway_id=$1", id); err != nil {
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
		result, err := tx.ExecContext(ctx, `INSERT INTO devices VALUES($1,$2,$3,$4)
 ON CONFLICT(id) DO UPDATE SET version=excluded.version,remark=excluded.remark WHERE devices.gateway_id=excluded.gateway_id`, id, d.Device.GatewayID, d.Version, d.Device.Remark)
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil {
			return err
		} else if count == 0 {
			return fmt.Errorf("%w：设备 %q 已归属其他网关", domain.ErrInvalid, id)
		}
	}
	// 先删除变更归属的旧功能，允许同一事务内交换两个功能的请求或采集方式。
	for key, oldPoint := range previous.Properties {
		p, ok := next.Properties[key]
		if ok && p.CommunicationID == oldPoint.CommunicationID && p.RequestID == oldPoint.RequestID && p.Version == oldPoint.Version && p.Property.History() == oldPoint.Property.History() && model.SameProperty(p.Property, oldPoint.Property) && p.Property.Remark == oldPoint.Property.Remark && p.Property.Unit == oldPoint.Property.Unit && p.Property.Scale() == oldPoint.Property.Scale() {
			continue
		}
		table := "collection_subscriptions"
		if oldPoint.RequestID != "" {
			table = "request_properties"
		}
		if err := exec("DELETE FROM "+table+" WHERE device_id=$1 AND id=$2", key.Device, key.Property); err != nil {
			return err
		}
		delete(previous.Properties, key)
	}
	for id, c := range next.Communications {
		if before, ok := previous.Communications[id]; ok && before.Version == c.Version {
			continue
		}
		if err := exec(`INSERT INTO communications(gateway_id,id,device_id,protocol,config,version) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(gateway_id,id) DO UPDATE SET protocol=excluded.protocol,config=excluded.config,version=excluded.version`, next.Devices[c.DeviceID].Device.GatewayID, id, c.DeviceID, c.Config.Protocol, string(c.Config.Config), c.Version); err != nil {
			return err
		}
	}
	for key, r := range next.Requests {
		if before, ok := previous.Requests[key]; ok && before.Version == r.Version {
			continue
		}
		if err := insertRequest(tx, next.Communications[key.CommunicationID].DeviceID, key.CommunicationID, r.Request, r.Version); err != nil {
			return err
		}
	}
	for key, p := range next.Properties {
		if _, kept := previous.Properties[key]; kept {
			continue
		}
		if err := insertPoint(tx, key.Device, p.CommunicationID, p.RequestID, p.Property, p.Version); err != nil {
			return err
		}
	}
	for key := range previous.Requests {
		if _, ok := next.Requests[key]; !ok {
			if err := exec("DELETE FROM collection_requests WHERE device_id=$1 AND communication_id=$2 AND id=$3", previous.Communications[key.CommunicationID].DeviceID, key.CommunicationID, key.RequestID); err != nil {
				return err
			}
		}
	}
	for k := range previous.Communications {
		if _, ok := next.Communications[k]; !ok {
			if err := exec("DELETE FROM communications WHERE gateway_id=$1 AND id=$2", id, k); err != nil {
				return err
			}
		}
	}
	for k := range previous.Devices {
		if _, ok := next.Devices[k]; !ok {
			if err := exec("DELETE FROM devices WHERE id=$1", k); err != nil {
				return err
			}
		}
	}
	if change.Version != old.Version {
		return exec("UPDATE gateways SET version=$1,report_interval=$2 WHERE id=$3", change.Version, interval, id)
	}
	return nil
}

func insertRequest(tx *sql.Tx, device, comm string, r model.CollectionRequest, version uint64) error {
	_, err := tx.Exec(`INSERT INTO collection_requests(device_id,communication_id,id,version,sampling_interval,config) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(device_id,communication_id,id) DO UPDATE SET version=excluded.version,sampling_interval=excluded.sampling_interval,config=excluded.config`, device, comm, r.ID, version, r.SamplingInterval, string(r.Config))
	return err
}
func insertPoint(tx *sql.Tx, device, comm, request string, p model.Property, v uint64) error {
	kind := p.TransformType
	if kind == "" {
		kind = "float32"
	}
	query := "INSERT INTO request_properties(device_id,id,communication_id,request_id,remark,unit,display_scale,transform_type,store_history,report_all_samples,priority_report,config) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)"
	var owner any = request
	if request == "" {
		query = "INSERT INTO collection_subscriptions(device_id,id,communication_id,version,remark,unit,display_scale,transform_type,store_history,report_all_samples,priority_report,config) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)"
		owner = v
	}
	_, err := tx.Exec(query, device, p.ID, comm, owner, p.Remark, p.Unit, p.Scale(), kind, p.History(), p.ReportAllSamples, p.PriorityReport, string(p.Config))
	return err
}
