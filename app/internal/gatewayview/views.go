package gatewayview

import (
	"sync"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type connectionKey struct{ device, channel string }

type Gateway struct {
	mu                  sync.Mutex
	id, name, session   string
	events              *GatewayEvents
	version, snapshotAt uint64
	removed             bool
	summary             Summary
	track               gatewayStateTracking
	channels            map[connectionKey]struct{}
	displayScales       map[model.Key]float64
	configPoints        map[model.Key]connectionKey
}

func New(id string, version uint64, config model.Configuration, events *GatewayEvents) *Gateway {
	g := &Gateway{id: id, events: events, summary: Summary{Connection: "unknown", Config: "unknown", Collection: "unknown", Log: "unknown"}}
	g.refreshViewFromPublishedConfig(version, config)
	g.events.Scales.Publish(PublishedScales{g.id, g.displayScales})
	g.publishSummary()
	return g
}

func (g *Gateway) Remove() {
	g.mu.Lock()
	defer g.mu.Unlock()
	// 让持有旧视图的采集流忽略后续上报，再通知大屏移除该网关。
	g.removed = true
	g.session = ""
	g.events.Removed.Publish(g.id)
}

func (g *Gateway) refreshViewFromPublishedConfig(version uint64, config model.Configuration) {
	// 按发布配置建立连接集合及功能到连接的映射，收到对应版本的快照后用来跟踪状态。
	g.version = version
	g.name = config.Name
	g.channels = make(map[connectionKey]struct{})
	g.displayScales = make(map[model.Key]float64)
	g.configPoints = make(map[model.Key]connectionKey)
	for _, d := range config.Devices {
		for _, c := range d.Communication {
			ch := connectionKey{d.ID, c.ID}
			g.channels[ch] = struct{}{}
			for p := range c.AllProperties() {
				key := model.Key{Device: d.ID, Property: p.ID}
				g.configPoints[key] = ch
				g.displayScales[key] = p.Scale()
			}
		}
	}
	g.summary.Devices = uint32(len(config.Devices))
	g.summary.Connections = uint32(len(g.channels))
	g.summary.Properties = uint32(len(g.configPoints))
}

func (g *Gateway) SetConfig(version uint64, config model.Configuration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	// 发布后立即刷新配置索引和显示名称，功能状态由网关后续快照确认。
	if g.version != version {
		g.track.matched = false
	}
	g.refreshViewFromPublishedConfig(version, config)
	g.events.Scales.Publish(PublishedScales{g.id, g.displayScales})
	g.publishSummary()
}
func (g *Gateway) Connection(session, state string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	// 新状态流接管会话。只有当前会话的断开才能把摘要改为离线。
	if state == "online" {
		g.session = session
	} else {
		if g.session != session {
			return
		}
		g.session = ""
	}
	if g.summary.Connection != state {
		var delta StateDelta
		delta.add("gateway", "", g.id, g.summary.Connection, state, model.Now())
		g.summary.Connection = state
		g.publishDelta(delta)
		g.publishSummary()
	}
}
func (g *Gateway) Status() Summary {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.statusSummary()
}

// 当前配置未经快照确认时，摘要将所有连接和功能计为未知。明细保留用于下次比较。
func (g *Gateway) statusSummary() Summary {
	s := g.summary
	if !g.track.matched {
		s.UnknownConnections, s.BadConnections = int(s.Connections), 0
		s.UnknownProperties, s.BadProperties = s.Properties, 0
	}
	return s
}
func storageStatus(code string) string {
	switch code {
	case "OK":
		return "ok"
	case "", "UNKNOWN":
		return "unknown"
	default:
		return code
	}
}
func (g *Gateway) applyRuntime(session string, s model.Snapshot) {
	g.mu.Lock()
	defer g.mu.Unlock()
	// 只接受当前状态流的快照，并丢弃时间更早的上报，避免大屏状态倒退。
	if g.session == "" || session != g.session || s.Timestamp < g.snapshotAt {
		return
	}
	g.snapshotAt = s.Timestamp
	status := s.Status
	v := &g.summary
	var delta StateDelta
	config, collection, log := storageStatus(status.Storage.Config.Status), storageStatus(status.Storage.Collection.Status), storageStatus(status.Storage.Log.Status)
	delta.add("storage", "", "config_database", v.Config, config, s.Timestamp)
	delta.add("storage", "", "collection_database", v.Collection, collection, s.Timestamp)
	delta.add("storage", "", "log_file", v.Log, log, s.Timestamp)
	v.Config, v.Collection, v.Log = config, collection, log

	// 版本无法对应时保留整份连接和功能状态，下一次匹配后再比较变化。
	if s.Version == g.version {
		g.trackSnapshot(s, &delta)
		v.Devices, v.Connections, v.Properties = status.DeviceTotal, status.ConnectionTotal, status.PropertyTotal
		v.UnknownConnections = len(g.track.connections.unknown)
		v.BadConnections = len(g.track.connections.issues)
		v.UnknownProperties, v.BadProperties = 0, 0
		for _, p := range g.track.points {
			switch p.state {
			case "unknown":
				v.UnknownProperties++
			case "ok":
			default:
				v.BadProperties++
			}
		}
	} else {
		g.track.matched = false
	}
	g.publishDelta(delta)
	g.publishSummary()
}

func (g *Gateway) applySamples(version, at uint64, items []model.Sample) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := &g.track
	if !t.matched || version != g.version {
		return
	}
	var delta StateDelta
	old := g.summary
	for _, r := range items {
		key := r.Key()
		p, ok := t.points[key]
		// 连接恢复前的采样不能解除未知状态。同一功能已有较新结果时，也跳过迟到的旧批次。
		if !ok || t.connections.state(p.channel) != "ok" || at <= t.recovered[p.channel] || at < p.at {
			continue
		}
		// 先扣除该功能原先占用的计数，再按本次结果归类，连续上报同一故障也只算一个异常功能。
		switch p.state {
		case "unknown":
			g.summary.UnknownProperties--
		case "ok":
		default:
			g.summary.BadProperties--
		}
		before := p.state
		p.at = at
		p.state = "ok"
		if r.Code != "" {
			p.state = r.Code
			g.summary.BadProperties++
		}
		delta.add("property", key.Device, key.Property, before, p.state, at)
		t.points[key] = p
	}
	g.publishDelta(delta)
	if old != g.summary {
		g.publishSummary()
	}
}
