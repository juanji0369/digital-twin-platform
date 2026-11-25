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
	mu      sync.Mutex
	scales  map[string]map[model.Key]float64
	rows    map[string]SummaryRow
	clients map[*Browser]bool
}

func NewHub() *Hub {
	return &Hub{scales: make(map[string]map[model.Key]float64), rows: map[string]SummaryRow{}, clients: map[*Browser]bool{}}
}
func (h *Hub) List(keyword string) []SummaryRow {
	h.mu.Lock()
	defer h.mu.Unlock()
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
func (h *Hub) Connect() *Browser {
	h.mu.Lock()
	defer h.mu.Unlock()
	// 在锁内先排入所有网关的当前摘要，再加入广播列表，使后续变化排在初始快照之后。
	b := &Browser{Queue: make(chan Message, len(h.rows)+128)}
	for _, r := range h.rows {
		b.Queue <- snapshotMessage(r)
	}
	h.clients[b] = true
	return b
}
func (h *Hub) Disconnect(b *Browser) { h.mu.Lock(); defer h.mu.Unlock(); delete(h.clients, b) }
func (h *Hub) Subscribe(b *Browser, groups []SubscriptionGroup) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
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
				scale, ok := h.scales[g.Gateway][model.Key{Device: d.Device, Property: p}]
				if !ok {
					scale = 1
				}
				subs[[3]string{g.Gateway, d.Device, p}] = sampleProcessor(scale)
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
	h.mu.Lock()
	defer h.mu.Unlock()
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
	h.mu.Lock()
	defer h.mu.Unlock()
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

// 每次设置订阅时固定乘数，之后发布配置不会改变这份订阅的刻度。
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
	h.mu.Lock()
	defer h.mu.Unlock()
	h.scales[id] = scales
}

func (h *Hub) samples(id string, at uint64, items []model.Sample) {
	h.mu.Lock()
	defer h.mu.Unlock()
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
type tracking struct {
	version     uint64
	matched     bool
	points      map[model.Key]functionState
	connections map[connectionKey]string
	recovered   map[connectionKey]uint64
}

func (g *Gateway) AttachDashboard(name string, h *Hub) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.name = name
	g.hub = h
	h.setScales(g.id, g.displayScales)
	g.publishSummary()
}
func (g *Gateway) publishSummary() {
	if g.hub == nil || g.removed {
		return
	}
	g.hub.change(SummaryRow{g.id, g.name, g.summary})
}
func (g *Gateway) trackSnapshot(s model.Snapshot) {
	t := &g.track
	// 只有快照版本能对应 App 已知配置时，才有依据跟踪各功能的状态。版本 0 对应空索引。
	if !t.matched || t.version != s.Version {
		next := tracking{version: s.Version, matched: s.Version == 0 || s.Version == g.version, connections: map[connectionKey]string{}, recovered: map[connectionKey]uint64{}, points: map[model.Key]functionState{}}
		if next.matched && s.Version != 0 {
			// 仍在原连接上的功能沿用已有状态。新增或换了连接的功能从未知开始。
			for key, channel := range g.configPoints {
				p, ok := t.points[key]
				if !ok || p.channel != channel {
					p = functionState{channel: channel, state: "unknown"}
				}
				next.points[key] = p
			}
			for ch := range g.channels {
				previous, ok := t.connections[ch]
				if !ok {
					previous = "UNKNOWN"
				}
				next.connections[ch] = previous
				next.recovered[ch] = t.recovered[ch]
			}
		}
		*t = next
	}
	// 把快照问题列表按连接索引。某个连接未出现在列表里，就视为已恢复或一直正常。
	issues := map[connectionKey]string{}
	for _, i := range s.Status.ConnectionIssues {
		issues[connectionKey{i.DeviceID, i.CommunicationID}] = i.Status
	}
	for ch, prev := range t.connections {
		cur := issues[ch]
		if cur == "" && prev != "" {
			// 连接从异常或未知恢复时记下快照时间，后续只用恢复之后的采样判定功能状态。
			t.recovered[ch] = s.Timestamp
		}
		t.connections[ch] = cur
	}
	// 连接未知或异常时，它关联的功能暂归为未知，等恢复后的采样再判断。
	for key, p := range t.points {
		if t.connections[p.channel] != "" {
			p.state = "unknown"
			t.points[key] = p
		}
	}
}
