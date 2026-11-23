package monitoring

import (
	"context"
	"sort"
	"sync"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type StatusView struct {
	GatewayID   string          `json:"gatewayId"`
	Connection  string          `json:"connection"`
	Version     uint64          `json:"version"`
	Runtime     *model.Snapshot `json:"runtime"`
	DeviceTotal int             `json:"deviceTotal"`
}

type Latest struct {
	model.Sample
	ReportedAt uint64 `json:"reportedAt"`
}
type Update struct {
	Type string
	Data any
}
type SnapshotView struct {
	Status  StatusView `json:"status"`
	Records []Latest   `json:"records"`
}

// Subscription 将连续变化按对象合并。快照及注册在同一同步边界内完成。
type Subscription struct {
	mu      sync.Mutex
	ready   chan struct{}
	closed  bool
	pending map[string]Update
	records map[model.Key]Latest
	order   []string
}

func (s *Subscription) Ready() <-chan struct{} { return s.ready }

func (s *Subscription) Drain() ([]Update, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	updates := make([]Update, 0, len(s.order))
	for _, key := range s.order {
		if key == "recordsChanged" {
			items := make([]Latest, 0, len(s.records))
			for _, r := range s.records {
				items = append(items, r)
			}
			updates = append(updates, Update{key, map[string]any{"records": items}})
		} else {
			updates = append(updates, s.pending[key])
		}
	}
	clear(s.records)
	clear(s.pending)
	s.order = s.order[:0]
	return updates, s.closed
}

func (s *Subscription) add(u Update) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if _, ok := s.pending[u.Type]; !ok {
		s.order = append(s.order, u.Type)
	}
	s.pending[u.Type] = u
	if u.Type == "recordsChanged" {
		for _, r := range u.Data.([]Latest) {
			s.records[r.Key()] = r
		}
		if len(s.records) > 4096 {
			s.closed = true
		}
	}
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

type Gateway struct {
	name         string
	hub          *Hub
	track        tracking
	configPoints map[model.Key]string
	mu           sync.Mutex
	id           string
	instanceID   string
	removed      bool
	connection   string
	session      string
	version      uint64
	devices      int
	channels     map[string]string
	properties   map[model.Key]struct{}
	runtime      *model.Snapshot
	latest       map[model.Key]Latest
	subs         map[*Subscription]bool
}

func New(id string, version uint64, config model.Configuration) *Gateway {
	gateway := &Gateway{id: id, instanceID: model.ID(), connection: "unknown", latest: map[model.Key]Latest{}, subs: map[*Subscription]bool{}}
	gateway.indexConfig(version, config)
	return gateway
}

func (g *Gateway) InstanceID() string { return g.instanceID }

func (g *Gateway) Remove() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.removed = true
	g.session = ""
	if g.hub != nil {
		g.hub.remove(g.id)
	}
	g.emit("gatewayRemoved", nil)
	clear(g.subs)
}

func (g *Gateway) indexConfig(version uint64, config model.Configuration) {
	g.version = version
	g.devices = len(config.Devices)
	g.channels = make(map[string]string)
	g.configPoints = map[model.Key]string{}
	g.properties = make(map[model.Key]struct{})
	for _, device := range config.Devices {
		for _, channel := range device.Communication {
			g.channels[channel.ID] = device.ID
			for _, property := range channel.Properties {
				key := model.Key{Device: device.ID, Property: property.ID}
				g.properties[key] = struct{}{}
				g.configPoints[key] = channel.ID
			}
		}
	}
}

func (g *Gateway) SetConfig(version uint64, config model.Configuration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.indexConfig(version, config)
	g.name = config.Name
	g.publishSummary()
	for key := range g.latest {
		if _, ok := g.properties[key]; !ok {
			delete(g.latest, key)
		}
	}
	g.emit("configChanged", map[string]any{"version": version})
	if g.runtime != nil {
		g.emit("runtimeChanged", map[string]any{"runtime": g.currentRuntime()})
	}
}

func (g *Gateway) Connection(session, state string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if state == "online" {
		g.session = session
	} else {
		if session != g.session {
			return
		}
		// 关闭流后拒绝旧会话中尚未分发的数据，包括凭据轮换时的在途消息。
		g.session = ""
	}
	if g.connection != state {
		g.connection = state
		g.publishSummary()
		g.emit("connectionChanged", map[string]any{"connection": state})
	}
}

func (g *Gateway) applyRecords(session string, at uint64, items []model.Sample) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.session == "" || g.session != session {
		return
	}
	var result []Latest
	for _, r := range items {
		key := r.Key()
		if _, ok := g.properties[key]; !ok || g.latest[key].Timestamp >= r.Timestamp {
			continue
		}
		latest := Latest{r, at}
		g.latest[key] = latest
		result = append(result, latest)
	}
	if len(result) > 0 {
		g.emit("recordsChanged", result)
	}
}

func (g *Gateway) applyRuntime(session string, s model.Snapshot) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.session == "" || session != g.session || g.runtime != nil && g.runtime.Timestamp > s.Timestamp {
		return
	}
	g.runtime = &s
	g.trackSnapshot(s)
	g.publishSummary()
	g.emit("runtimeChanged", map[string]any{"runtime": g.currentRuntime()})
}

func (g *Gateway) currentRuntime() *model.Snapshot {
	if g.runtime == nil {
		return nil
	}
	s := *g.runtime
	s.Status.ConnectionIssues = []model.Issue{}
	for _, i := range g.runtime.Status.ConnectionIssues {
		if device, ok := g.channels[i.CommunicationID]; ok && device == i.DeviceID {
			s.Status.ConnectionIssues = append(s.Status.ConnectionIssues, i)
		}
	}
	return &s
}

func (g *Gateway) status() StatusView {
	return StatusView{g.id, g.connection, g.version, g.currentRuntime(), g.devices}
}

func (g *Gateway) Status() StatusView {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.status()
}

func (g *Gateway) Subscribe() (*Subscription, SnapshotView) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.removed {
		return nil, SnapshotView{}
	}
	s := &Subscription{ready: make(chan struct{}, 1), pending: map[string]Update{}, records: map[model.Key]Latest{}}
	view := SnapshotView{Status: g.status(), Records: make([]Latest, 0, len(g.latest))}
	for _, r := range g.latest {
		view.Records = append(view.Records, r)
	}
	sort.Slice(view.Records, func(i, j int) bool {
		a, b := view.Records[i], view.Records[j]
		if a.DeviceID != b.DeviceID {
			return a.DeviceID < b.DeviceID
		}
		return a.PropertyID < b.PropertyID
	})
	g.subs[s] = true
	return s, view
}

func (g *Gateway) Unsubscribe(s *Subscription) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.subs, s)
}

func (g *Gateway) emit(kind string, data any) {
	for s := range g.subs {
		s.add(Update{kind, data})
	}
}

func (g *Gateway) ReportBatch(ctx context.Context, version, at uint64, items []model.Sample) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if ctx.Err() != nil || g.removed {
		return
	}
	if g.hub != nil {
		g.hub.samples(g.id, at, items)
	}
	if t := &g.track; t.matched && t.version == version {
		for _, r := range items {
			k := r.Key()
			p, ok := t.points[k]
			if !ok || t.connections[p.channel] != "" || at <= t.recovered[p.channel] || at < p.at {
				continue
			}
			p.at = at
			p.state = "ok"
			if r.Code != "" {
				p.state = "issue"
			}
			t.points[k] = p
		}
		g.publishSummary()
	}
	result := make([]Latest, 0, len(items))
	for _, r := range items {
		latest := Latest{r, at}
		result = append(result, latest)
		if g.runtime != nil && g.runtime.Version == version && g.version == version {
			if _, ok := g.properties[r.Key()]; ok && g.latest[r.Key()].Timestamp <= at {
				g.latest[r.Key()] = latest
			}
		}
	}
	g.emit("recordsChanged", result)
}
