package domain

import (
	"bytes"
	"encoding/json"
	"reflect"
	"sort"
	"strings"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

// 对象增删记录对象路径，字段修改记录叶子路径；数组重排不改变对象身份。
func ChangedPaths(before, after model.Configuration) ([]string, error) {
	decode := func(c model.Configuration) (map[string]any, error) {
		raw, err := json.Marshal(c)
		if err != nil {
			return nil, err
		}
		var tree map[string]any
		d := json.NewDecoder(bytes.NewReader(raw))
		// 保留 JSON 数字原始精度，避免转成浮点数后把大整数的变化漏掉。
		d.UseNumber()
		err = d.Decode(&tree)
		return tree, err
	}
	old, err := decode(before)
	if err != nil {
		return nil, err
	}
	next, err := decode(after)
	if err != nil {
		return nil, err
	}
	paths := []string{}
	diffFields(old, next, "", 0, &paths)
	sort.Strings(paths)
	return paths, nil
}

var selectorEscape = strings.NewReplacer(`\`, `\\`, "]", `\]`)

func diffFields(old, next map[string]any, parent string, level int, paths *[]string) {
	keys := map[string]bool{}
	for k := range old {
		keys[k] = true
	}
	for k := range next {
		keys[k] = true
	}
	for k := range keys {
		path := k
		if parent != "" {
			path = parent + "." + k
		}
		left, had := old[k]
		right, has := next[k]
		if had && has && reflect.DeepEqual(left, right) {
			continue
		}
		// 设备、通信配置和功能列表按对象 ID 对比。普通参数对象继续逐字段比较。
		if level == 0 && k == "devices" || level == 1 && k == "communication" || level == 2 && (k == "requests" || k == "subscriptions") || level == 3 && k == "properties" {
			diffObjects(left, right, path, level+1, paths)
			continue
		}
		a, isMap := left.(map[string]any)
		b, alsoMap := right.(map[string]any)
		if isMap && alsoMap {
			diffFields(a, b, path, -1, paths)
		} else {
			*paths = append(*paths, path)
		}
	}
}

func diffObjects(before, after any, path string, level int, paths *[]string) {
	objectsByID := func(v any) map[string]map[string]any {
		items, _ := v.([]any)
		m := make(map[string]map[string]any, len(items))
		for _, item := range items {
			o := item.(map[string]any)
			m[o["id"].(string)] = o
		}
		return m
	}
	// 按 ID 配对发布前后的对象。调整功能在数组中的顺序时，审计路径仍指向同一个功能。
	beforeByID, afterByID := objectsByID(before), objectsByID(after)
	objectPath := func(id string) string { return path + "[id=" + selectorEscape.Replace(id) + "]" }
	for id, old := range beforeByID {
		if next, ok := afterByID[id]; ok {
			diffFields(old, next, objectPath(id), level, paths)
		} else {
			*paths = append(*paths, objectPath(id))
		}
	}
	for id := range afterByID {
		if _, ok := beforeByID[id]; !ok {
			*paths = append(*paths, objectPath(id))
		}
	}
}
