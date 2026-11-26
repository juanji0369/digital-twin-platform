package gatewayview

import (
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"math"
	"sort"
	"strings"
	"sync"
)

type Summary struct {
	Connection         string `json:"connection"`
	Devices            uint32 `json:"device_total"`
	Connections        uint32 `json:"connection_total"`
	UnknownConnections int    `json:"connection_unknown"`
	BadConnections     int    `json:"connection_issues"`
	Properties         uint32 `json:"property_total"`
	UnknownProperties  uint32 `json:"property_unknown"`
	BadProperties      uint32 `json:"property_issues"`
	Config             string `json:"config_database"`
	Collection         string `json:"collection_database"`
	Log                string `json:"log_file"`
}
type SummaryRow struct {
	ID     string  `json:"gatewayId"`
	Name   string  `json:"name"`
	Status Summary `json:"status"`
}
type Message struct {
	Type    string `json:"type"`
	Gateway string `json:"gatewayId"`
	Data    any    `json:"data"`
}
type SubscriptionGroup struct {
	Gateway string `json:"gatewayId"`
	Devices []struct {
		Device     string   `json:"deviceId"`
		Properties []string `json:"properties"`
	} `json:"devices"`
}
type Browser struct {
	Queue chan Message
	subs  map[[3]string]func(model.Sample) liveSample
}
type Hub struct {
	queueMu sync.Mutex
	pending []func()
	running bool
	scales  map[string]map[model.Key]float64
	rows    map[string]SummaryRow
	clients map[*Browser]bool
}

func NewHub() *Hub {
	return &Hub{scales: make(map[string]map[model.Key]float64), rows: map[string]SummaryRow{}, clients: map[*Browser]bool{}}
}
func (h *Hub) List(keyword string) (items []SummaryRow) {
	h.runInOrder(func() { items = h.list(keyword) })
	return
}
func (h *Hub) list(keyword string) []SummaryRow {
	items := []SummaryRow{}
	keyword = strings.ToLower(keyword)
	for _, r := range h.rows {
		if strings.Contains(strings.ToLower(r.ID), keyword) || strings.Contains(strings.ToLower(r.Name), keyword) {
			items = append(items, r)
		}
	}
	// 分页前按网关 ID 固定顺序，避免每次遍历 Map 得到不同的网关排列。
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items
}
func snapshotMessage(r SummaryRow) Message {
	return Message{"snapshot", r.ID, map[string]any{"name": r.Name, "status": r.Status}}
}
func (h *Hub) Connect() (b *Browser) {
	h.runInOrder(func() { b = h.connect() })
	return
}
func (h *Hub) connect() *Browser {
	// 先排入所有网关的当前摘要，再加入广播列表，使后续变化排在初始快照之后。
	b := &Browser{Queue: make(chan Message, len(h.rows)+128)}
	for _, r := range h.rows {
		b.Queue <- snapshotMessage(r)
	}
	h.clients[b] = true
	return b
}
func (h *Hub) Disconnect(b *Browser) { h.runInOrder(func() { delete(h.clients, b) }) }
func (h *Hub) Subscribe(b *Browser, groups []SubscriptionGroup) (ok bool) {
	h.runInOrder(func() { ok = h.subscribe(b, groups) })
	return
}
func (h *Hub) subscribe(b *Browser, groups []SubscriptionGroup) bool {
	subs := map[[3]string]func(model.Sample) liveSample{}
	for _, g := range groups {
		if g.Gateway == "" || len(g.Devices) == 0 {
			return false
		}
		for _, d := range g.Devices {
			if d.Device == "" || len(d.Properties) == 0 {
				return false
			}
			for _, p := range d.Properties {
				if p == "" {
					return false
				}
				key := [3]string{g.Gateway, d.Device, p}
				subs[key] = h.subscriptionProcessor(key)
			}
		}
	}
	// 整份订阅通过校验后才替换旧集合。空列表表示取消该浏览器的全部采样订阅。
	b.subs = subs
	return true
}
func (h *Hub) send(b *Browser, m Message) {
	select {
	case b.Queue <- m:
	default:
		delete(h.clients, b)
		// 结束这个浏览器的推送，避免已满的队列阻塞其他客户端。
		close(b.Queue)
	}
}
func (h *Hub) change(r SummaryRow) {
	// 只广播实际变化。第一次出现的网关先发登记事件，再发初始摘要。
	old, ok := h.rows[r.ID]
	if ok && old == r {
		return
	}
	h.rows[r.ID] = r
	for b := range h.clients {
		if !ok {
			h.send(b, Message{"gatewayCreated", r.ID, struct{}{}})
		}
		// 浏览器队列满时 send 会移除连接，继续发送摘要前要检查它是否仍在列表中。
		if h.clients[b] {
			h.send(b, snapshotMessage(r))
		}
	}
}
func (h *Hub) remove(id string) {
	// 删除网关时同时清理各浏览器对该网关的订阅，防止同 ID 重新登记后沿用旧订阅。
	delete(h.rows, id)
	delete(h.scales, id)
	for b := range h.clients {
		for k := range b.subs {
			if k[0] == id {
				delete(b.subs, k)
			}
		}
		h.send(b, Message{"gatewayDeleted", id, struct{}{}})
	}
}

type liveSample struct {
	Device    string   `json:"deviceId"`
	Property  string   `json:"propertyId"`
	Value     *float64 `json:"value,omitempty"`
	Code      string   `json:"code,omitempty"`
	Precision string   `json:"transformType,omitempty"`
}

type SampleReport struct {
	Timestamp uint64       `json:"timestamp"`
	Samples   []liveSample `json:"samples"`
}

func (h *Hub) subscriptionProcessor(key [3]string) func(model.Sample) liveSample {
	scale, ok := h.scales[key[0]][model.Key{Device: key[1], Property: key[2]}]
	if !ok {
		scale = 1
	}
	return sampleProcessor(scale)
}

// 与浏览器的全量订阅命令共用队列，使旧订阅的刷新不会覆盖用户刚修改的选择。
func (h *Hub) RefreshSubscriptions(id string) {
	h.enqueue(func() {
		for b := range h.clients {
			for key := range b.subs {
				if key[0] == id {
					b.subs[key] = h.subscriptionProcessor(key)
				}
			}
		}
	})
}

func sampleProcessor(scale float64) func(model.Sample) liveSample {
	return func(r model.Sample) liveSample {
		s := liveSample{r.DeviceID, r.PropertyID, nil, r.Code, r.TransformType}
		if r.Value != nil {
			value := *r.Value * scale
			if math.IsInf(value, 0) {
				s.Code = "CONVERSION_ERROR"
			} else {
				// 只放大小数部分取整，避免很大的有限值在舍入时溢出。
				whole, fraction := math.Modf(value)
				rounded := whole + math.Round(fraction*100)/100
				if rounded == 0 {
					rounded = 0
				} // 将负零也显示为 0。
				s.Value = &rounded
			}
		}
		return s
	}
}

func (h *Hub) setScales(id string, scales map[model.Key]float64) {
	h.scales[id] = scales
}

func (h *Hub) samples(id string, at uint64, items []model.Sample) {
	// 每个浏览器只收到它订阅的功能。仍沿用网关原批次时间，便于大屏对齐曲线。
	for b := range h.clients {
		var selected []liveSample
		for _, r := range items {
			if process := b.subs[[3]string{id, r.DeviceID, r.PropertyID}]; process != nil {
				selected = append(selected, process(r))
			}
		}
		if len(selected) > 0 {
			h.send(b, Message{"samplesReported", id, SampleReport{at, selected}})
		}
	}
}

type functionState struct {
	channel connectionKey
	state   string
	at      uint64
}
type connectionProblems struct {
	unknown map[connectionKey]struct{}
	issues  map[connectionKey]string
}

func (problems connectionProblems) state(ch connectionKey) string {
	if _, ok := problems.unknown[ch]; ok {
		return "unknown"
	}
	if code, ok := problems.issues[ch]; ok {
		return code
	}
	return "ok"
}

type gatewayStateTracking struct {
	matched     bool
	points      map[model.Key]functionState
	connections connectionProblems
	recovered   map[connectionKey]uint64
}

func (g *Gateway) publishSummary() {
	if !g.removed {
		g.events.Summaries.Publish(SummaryRow{g.id, g.name, g.statusSummary()})
	}
}
func (g *Gateway) trackSnapshot(s model.Snapshot, delta *StateDelta) {
	t := &g.track
	if !t.matched {
		points := make(map[model.Key]functionState, len(g.configPoints))
		for key, channel := range g.configPoints {
			p, exists := t.points[key]
			if !exists || p.channel != channel {
				if exists {
					delta.add("property", key.Device, key.Property, p.state, "unknown", s.Timestamp)
				}
				p = functionState{channel: channel, state: "unknown"}
			}
			points[key] = p
		}
		t.points = points
		if t.recovered == nil {
			t.recovered = make(map[connectionKey]uint64)
		}
		for ch := range t.recovered {
			if _, exists := g.channels[ch]; !exists {
				delete(t.recovered, ch)
			}
		}
		if t.connections.unknown == nil {
			t.connections.unknown = make(map[connectionKey]struct{})
		}
		for ch := range g.channels {
			// 已确认正常的连接有恢复时间，未知和异常连接在问题索引中。
			// 三处都没有记录的连接从未知开始，由本次快照确认。
			if _, confirmed := t.recovered[ch]; !confirmed && t.connections.state(ch) == "ok" {
				t.connections.unknown[ch] = struct{}{}
			}
		}
		t.matched = true
	}

	// 问题列表是完整快照。仍在配置中的连接若未列出，本次状态为正常。
	next := connectionProblems{unknown: make(map[connectionKey]struct{}), issues: make(map[connectionKey]string)}
	for _, issue := range s.Status.ConnectionIssues {
		ch := connectionKey{issue.DeviceID, issue.CommunicationID}
		state := issue.Status
		if state == "UNKNOWN" {
			state = "unknown"
			next.unknown[ch] = struct{}{}
		} else {
			next.issues[ch] = state
		}
		delta.add("connection", ch.device, ch.channel, t.connections.state(ch), state, s.Timestamp)
	}
	checkRecovery := func(ch connectionKey, previous string) {
		if _, exists := g.channels[ch]; exists && next.state(ch) == "ok" {
			t.recovered[ch] = s.Timestamp
			delta.add("connection", ch.device, ch.channel, previous, "ok", s.Timestamp)
		}
	}
	for ch := range t.connections.unknown {
		checkRecovery(ch, "unknown")
	}
	for ch, code := range t.connections.issues {
		checkRecovery(ch, code)
	}
	t.connections = next
	for key, p := range t.points {
		if next.state(p.channel) != "ok" && p.state != "unknown" {
			delta.add("property", key.Device, key.Property, p.state, "unknown", s.Timestamp)
			p.state = "unknown"
			t.points[key] = p
		}
	}
}
