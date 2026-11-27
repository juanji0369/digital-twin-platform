package status

import (
	"sort"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

// Tracker 汇总生成快照的状态。调用方在网关运行状态锁内读取和更新它。
type Tracker struct {
	deviceTotal, connectionTotal, propertyTotal uint32
	issues                                      map[string]model.Issue
	cache                                       string
	faults                                      map[string]string
}

func NewTracker() *Tracker {
	return &Tracker{issues: map[string]model.Issue{}, cache: "UNKNOWN", faults: map[string]string{}}
}

func (t *Tracker) SetTotals(devices, connections, properties uint32) bool {
	// 运行时用返回值判断统计总数变化是否需要更新状态。
	changed := t.deviceTotal != devices || t.connectionTotal != connections || t.propertyTotal != properties
	t.deviceTotal, t.connectionTotal, t.propertyTotal = devices, connections, properties
	return changed
}

func (t *Tracker) SetConnection(id, device, code string) bool {
	old, exists := t.issues[id]
	// 异常表只保存当前故障，连接恢复后删除对应条目。
	if code == "OK" {
		delete(t.issues, id)
		return exists
	}
	// 相同故障不刷新出现时间，避免驱动反复上报产生额外快照。
	if exists && old.Status == code {
		return false
	}
	t.issues[id] = model.Issue{DeviceID: device, CommunicationID: id, State: model.State{Status: code, Timestamp: model.Now()}}
	return true
}

func (t *Tracker) RemoveConnection(id string) { delete(t.issues, id) }

func (t *Tracker) SetCache(operation, code string) bool {
	faults := t.faults
	// 按操作分别登记故障，成功只清除本次操作对应的记录。
	if code != "" {
		faults[operation] = code
	} else {
		delete(faults, operation)
	}
	if len(faults) > 0 {
		if faults[operation] == "" {
			for _, existing := range faults {
				// 其他操作仍报当前错误时，保留当前状态。
				if existing == t.cache {
					return false
				}
			}
			keys := make([]string, 0, len(faults))
			for key := range faults {
				keys = append(keys, key)
			}
			// 原状态已经恢复时，按操作名稳定选择一个仍存在的故障。
			sort.Strings(keys)
			code = faults[keys[0]]
		}
	} else {
		code = "OK"
	}
	// 只有汇总状态发生变化时才需要触发新的快照。
	if t.cache != code {
		t.cache = code
		return true
	}
	return false
}

func (t *Tracker) Snapshot(version uint64) model.Snapshot {
	s := model.Snapshot{Timestamp: model.Now(), Version: version, Status: model.Runtime{
		DeviceTotal: t.deviceTotal, ConnectionTotal: t.connectionTotal, PropertyTotal: t.propertyTotal,
		ConnectionIssues: make([]model.Issue, 0, len(t.issues)), CollectionDatabase: t.cache}}
	// 拷贝异常条目到独立切片，让生成的快照可以交给历史或上报流程。
	for _, issue := range t.issues {
		s.Status.ConnectionIssues = append(s.Status.ConnectionIssues, issue)
	}
	// 按固定顺序生成异常列表，避免映射遍历顺序影响快照。
	sort.Slice(s.Status.ConnectionIssues, func(i, j int) bool {
		return s.Status.ConnectionIssues[i].CommunicationID < s.Status.ConnectionIssues[j].CommunicationID
	})
	return s
}
