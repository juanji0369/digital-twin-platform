package monitoring

import (
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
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
	subs  map[[3]string]bool
}
type Hub struct {
	mu      sync.Mutex
	rows    map[string]SummaryRow
	clients map[*Browser]bool
}

func NewHub() *Hub { return &Hub{rows: map[string]SummaryRow{}, clients: map[*Browser]bool{}} }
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
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items
}
func snapshotMessage(r SummaryRow) Message {
	return Message{"snapshot", r.ID, map[string]any{"name": r.Name, "status": r.Status}}
}
func (h *Hub) Connect() *Browser {
	h.mu.Lock()
	defer h.mu.Unlock()
	b := &Browser{Queue: make(chan Message, len(h.rows)+128)}
	for _, r := range h.rows {
		b.Queue <- snapshotMessage(r)
	}
	h.clients[b] = true
	return b
}
func (h *Hub) Disconnect(b *Browser) { h.mu.Lock(); defer h.mu.Unlock(); delete(h.clients, b) }
func (h *Hub) Subscribe(b *Browser, groups []SubscriptionGroup) bool {
	subs := map[[3]string]bool{}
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
				subs[[3]string{g.Gateway, d.Device, p}] = true
			}
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	b.subs = subs
	return true
}
func (h *Hub) send(b *Browser, m Message) {
	select {
	case b.Queue <- m:
	default:
		delete(h.clients, b)
		close(b.Queue)
	}
}
func (h *Hub) change(r SummaryRow) {
	h.mu.Lock()
	defer h.mu.Unlock()
	old, ok := h.rows[r.ID]
	if ok && old == r {
		return
	}
	h.rows[r.ID] = r
	for b := range h.clients {
		if !ok {
			h.send(b, Message{"gatewayCreated", r.ID, struct{}{}})
		}
		if h.clients[b] {
			h.send(b, snapshotMessage(r))
		}
	}
}
func (h *Hub) remove(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.rows, id)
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

func (h *Hub) samples(id string, at uint64, items []model.Sample) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for b := range h.clients {
		var selected []liveSample
		for _, r := range items {
			if b.subs[[3]string{id, r.DeviceID, r.PropertyID}] {
				selected = append(selected, liveSample{r.DeviceID, r.PropertyID, r.Value, r.Code, r.TransformType})
			}
		}
		if len(selected) > 0 {
			h.send(b, Message{"samplesReported", id, SampleReport{at, selected}})
		}
	}
}

type functionState struct {
	channel string
	state   string
	at      uint64
}
type tracking struct {
	version     uint64
	matched     bool
	points      map[model.Key]functionState
	connections map[string]string
	recovered   map[string]uint64
}

func (g *Gateway) AttachDashboard(name string, h *Hub) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.name = name
	g.hub = h
	g.publishSummary()
}
func (g *Gateway) publishSummary() {
	if g.hub == nil || g.removed {
		return
	}
	s := Summary{Connection: g.connection, Config: "unknown", Collection: "unknown", Log: "unknown"}
	if r := g.runtime; r != nil {
		s.Devices = r.Status.DeviceTotal
		s.Properties = r.Status.PropertyTotal
		s.Connections = r.Status.ConnectionTotal
		storage := func(v string) string {
			switch v {
			case "OK":
				return "ok"
			case "UNKNOWN", "":
				return "unknown"
			default:
				return v
			}
		}
		s.Config = storage(r.Status.Storage.Config.Status)
		s.Collection = storage(r.Status.Storage.Collection.Status)
		s.Log = storage(r.Status.Storage.Log.Status)
		for _, i := range r.Status.ConnectionIssues {
			if i.Status == "UNKNOWN" {
				s.UnknownConnections++
			} else {
				s.BadConnections++
			}
		}
		if !g.track.matched {
			s.UnknownProperties = s.Properties
		} else {
			for _, p := range g.track.points {
				switch p.state {
				case "unknown":
					s.UnknownProperties++
				case "issue":
					s.BadProperties++
				}
			}
		}
	}
	g.hub.change(SummaryRow{g.id, g.name, s})
}
func (g *Gateway) trackSnapshot(s model.Snapshot) {
	t := &g.track
	if !t.matched || t.version != s.Version {
		next := tracking{version: s.Version, matched: s.Version == 0 || s.Version == g.version, connections: map[string]string{}, recovered: map[string]uint64{}, points: map[model.Key]functionState{}}
		if next.matched && s.Version != 0 {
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
	issues := map[string]string{}
	for _, i := range s.Status.ConnectionIssues {
		issues[i.CommunicationID] = i.Status
	}
	for ch, prev := range t.connections {
		cur := issues[ch]
		if cur == "" && prev != "" {
			t.recovered[ch] = s.Timestamp
		}
		t.connections[ch] = cur
	}
	for key, p := range t.points {
		if t.connections[p.channel] != "" {
			p.state = "unknown"
			t.points[key] = p
		}
	}
}
