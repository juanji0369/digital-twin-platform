package domain

import (
	"cmp"
	"slices"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

func ValidBatch(id string, reportedAt uint64, items []model.Sample) bool {
	if id == "" || reportedAt == 0 || len(items) == 0 {
		return false
	}
	// 同一批上报中，同一设备功能和毫秒只能有一个结果。发现重复时整批退回。
	type sampleTime struct {
		key model.Key
		at  uint64
	}
	seen := make(map[sampleTime]struct{}, len(items))
	for _, item := range items {
		if !item.Valid() {
			return false
		}
		key := sampleTime{item.Key(), item.Timestamp}
		if _, ok := seen[key]; ok {
			return false
		}
		seen[key] = struct{}{}
	}
	return true
}

func NormalizeSnapshot(snapshot model.Snapshot) (model.Snapshot, bool) {
	validState := func(state model.State) bool {
		return state.Status != ""
	}
	status := snapshot.Status
	if snapshot.Timestamp == 0 || status.CollectionDatabase == "" {
		return model.Snapshot{}, false
	}
	// 每条异常必须定位到一个连接，而且同一连接只能出现一次，后续才能按连接建立状态索引。
	issues := make([]model.Issue, 0, len(status.ConnectionIssues))
	seen := make(map[[2]string]struct{}, len(status.ConnectionIssues))
	for _, issue := range status.ConnectionIssues {
		key := [2]string{issue.DeviceID, issue.CommunicationID}
		_, duplicate := seen[key]
		if duplicate || key[0] == "" || key[1] == "" || issue.Status == "OK" || !validState(issue.State) {
			return model.Snapshot{}, false
		}
		seen[key] = struct{}{}
		issues = append(issues, issue)
	}

	// 先排序再做审计去重，使同一快照的连接问题顺序不影响识别。
	slices.SortFunc(issues, func(a, b model.Issue) int {
		if order := cmp.Compare(a.DeviceID, b.DeviceID); order != 0 {
			return order
		}
		return cmp.Compare(a.CommunicationID, b.CommunicationID)
	})
	snapshot.Status.ConnectionIssues = issues
	return snapshot, true
}
