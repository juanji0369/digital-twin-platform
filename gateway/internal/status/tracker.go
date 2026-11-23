package status

import (
	"sort"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

// Tracker 汇总生成快照的状态。调用方在网关运行状态锁内读取和更新它。
type Tracker struct {
	deviceTotal, connectionTotal, propertyTotal uint32
	issues                                      map[string]model.Issue
	storage                                     model.Storage
	configFaults, collectionFaults              map[string]string
	logRead, logWrite                           string
}

func NewTracker() *Tracker {
	unknown := model.State{Status: "UNKNOWN", Timestamp: model.Now()}
	return &Tracker{
		issues:           map[string]model.Issue{},
		storage:          model.Storage{Config: unknown, Collection: unknown, Log: unknown},
		configFaults:     map[string]string{},
		collectionFaults: map[string]string{},
	}
}

func (t *Tracker) SetTotals(devices, connections, properties uint32) bool {
	changed := t.deviceTotal != devices || t.connectionTotal != connections || t.propertyTotal != properties
	t.deviceTotal, t.connectionTotal, t.propertyTotal = devices, connections, properties
	return changed
}

func (t *Tracker) SetConnection(id, device, code string) bool {
	old, exists := t.issues[id]
	if code == "OK" {
		delete(t.issues, id)
		return exists
	}
	if exists && old.Status == code {
		return false
	}
	t.issues[id] = model.Issue{DeviceID: device, CommunicationID: id, State: model.State{Status: code, Timestamp: model.Now()}}
	return true
}

func (t *Tracker) RemoveConnection(id string) { delete(t.issues, id) }

func (t *Tracker) HistoryReady() bool { return t.storage.Collection.Status == "OK" }

func (t *Tracker) SetStorage(config bool, operation, code string) bool {
	faults, state := t.collectionFaults, &t.storage.Collection
	if config {
		faults, state = t.configFaults, &t.storage.Config
	}
	if code != "" {
		faults[operation] = code
	} else {
		delete(faults, operation)
	}
	if len(faults) > 0 {
		if faults[operation] == "" {
			for _, existing := range faults {
				if existing == state.Status {
					return false
				}
			}
			keys := make([]string, 0, len(faults))
			for key := range faults {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			code = faults[keys[0]]
		}
	} else {
		code = "OK"
	}
	if state.Status != code {
		*state = model.State{Status: code, Timestamp: model.Now()}
		return true
	}
	return false
}

func (t *Tracker) SetLog(read bool, code string) bool {
	if read {
		t.logRead = code
	} else {
		t.logWrite = code
	}
	// 成功写日志不能清除读故障，只有对应操作恢复后才更新为正常。
	if t.logWrite != "" && t.logWrite != "OK" {
		code = t.logWrite
	} else if t.logRead != "" && t.logRead != "OK" {
		code = t.logRead
	}
	if t.storage.Log.Status != code {
		t.storage.Log = model.State{Status: code, Timestamp: model.Now()}
		return true
	}
	return false
}

func (t *Tracker) Snapshot(version uint64) model.Snapshot {
	s := model.Snapshot{Timestamp: model.Now(), Version: version, Status: model.Runtime{
		DeviceTotal: t.deviceTotal, ConnectionTotal: t.connectionTotal, PropertyTotal: t.propertyTotal,
		ConnectionIssues: make([]model.Issue, 0, len(t.issues)), Storage: t.storage}}
	for _, issue := range t.issues {
		s.Status.ConnectionIssues = append(s.Status.ConnectionIssues, issue)
	}
	sort.Slice(s.Status.ConnectionIssues, func(i, j int) bool {
		return s.Status.ConnectionIssues[i].CommunicationID < s.Status.ConnectionIssues[j].CommunicationID
	})
	return s
}
