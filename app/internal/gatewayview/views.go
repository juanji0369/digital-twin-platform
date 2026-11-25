package gatewayview

import (
	"context"
	"sync"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type connectionKey struct{ device, channel string }

type Gateway struct {
	mu                            sync.Mutex
	id, instanceID, name, session string
	version, snapshotAt           uint64
	removed                       bool
	hub                           *Hub
	summary                       Summary
	track                         tracking
	channels                      map[connectionKey]struct{}
	displayScales                 map[model.Key]float64
	configPoints                  map[model.Key]connectionKey
}

func New(id string, version uint64, config model.Configuration) *Gateway {
	g := &Gateway{id: id, instanceID: model.ID(), summary: Summary{Connection: "unknown", Config: "unknown", Collection: "unknown", Log: "unknown"}}
	g.indexConfig(version, config)
	return g
}

func (g *Gateway) InstanceID() string { return g.instanceID }

func (g *Gateway) Remove() {
	g.mu.Lock()
	defer g.mu.Unlock()
	// 让持有旧视图的采集流忽略后续上报，再通知大屏移除该网关。
	g.removed = true
	g.session = ""
	if g.hub != nil {
		g.hub.remove(g.id)
	}
}

func (g *Gateway) indexConfig(version uint64, config model.Configuration) {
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
			for _, p := range c.Properties {
				key := model.Key{Device: d.ID, Property: p.ID}
				g.configPoints[key] = ch
				g.displayScales[key] = p.Scale()
			}
		}
	}
}

func (g *Gateway) SetConfig(version uint64, config model.Configuration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	// 发布后立即刷新配置索引和显示名称，功能状态由网关后续快照确认。
	g.indexConfig(version, config)
	if g.hub != nil {
		g.hub.setScales(g.id, g.displayScales)
	}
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
		g.summary.Connection = state
		g.publishSummary()
	}
}
func (g *Gateway) Status() Summary {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.summary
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
	g.trackSnapshot(s)
	status := s.Status
	v := &g.summary
	v.Devices, v.Connections, v.Properties = status.DeviceTotal, status.ConnectionTotal, status.PropertyTotal
	v.Config, v.Collection, v.Log = storageStatus(status.Storage.Config.Status), storageStatus(status.Storage.Collection.Status), storageStatus(status.Storage.Log.Status)
	// 连接计数以整份快照为准。未知和其他异常分别统计，未列出的连接视为正常。
	v.UnknownConnections, v.BadConnections = 0, 0
	for _, i := range status.ConnectionIssues {
		if i.Status == "UNKNOWN" {
			v.UnknownConnections++
		} else {
			v.BadConnections++
		}
	}
	v.UnknownProperties, v.BadProperties = 0, 0
	if !g.track.matched {
		// 快照版本和功能配置尚未对应，先把网关报告的全部功能计入未知。
		v.UnknownProperties = v.Properties
	} else {
		for _, p := range g.track.points {
			switch p.state {
			case "unknown":
				v.UnknownProperties++
			case "issue":
				v.BadProperties++
			}
		}
	}
	g.publishSummary()
}

func (g *Gateway) ReportBatch(ctx context.Context, version, at uint64, items []model.Sample) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if ctx.Err() != nil || g.removed {
		return
	}
	if g.hub != nil {
		// 先按订阅推送曲线数据。下面更新摘要计数时，还需要核对采样所属的配置版本。
		g.hub.samples(g.id, at, items)
	}
	t := &g.track
	if !t.matched || t.version != version {
		return
	}
	old := g.summary
	for _, r := range items {
		key := r.Key()
		p, ok := t.points[key]
		// 连接恢复前的采样不能解除未知状态。同一功能已有较新结果时，也跳过迟到的旧批次。
		if !ok || t.connections[p.channel] != "" || at <= t.recovered[p.channel] || at < p.at {
			continue
		}
		// 先扣除该功能原先占用的计数，再按本次结果归类，连续上报同一故障也只算一个异常功能。
		switch p.state {
		case "unknown":
			g.summary.UnknownProperties--
		case "issue":
			g.summary.BadProperties--
		}
		p.at = at
		p.state = "ok"
		if r.Code != "" {
			p.state = "issue"
			g.summary.BadProperties++
		}
		t.points[key] = p
	}
	if old != g.summary {
		g.publishSummary()
	}
}
