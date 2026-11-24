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
	g.removed = true
	g.session = ""
	if g.hub != nil {
		g.hub.remove(g.id)
	}
}

func (g *Gateway) indexConfig(version uint64, config model.Configuration) {
	g.version = version
	g.name = config.Name
	g.channels = make(map[connectionKey]struct{})
	g.configPoints = make(map[model.Key]connectionKey)
	for _, d := range config.Devices {
		for _, c := range d.Communication {
			ch := connectionKey{d.ID, c.ID}
			g.channels[ch] = struct{}{}
			for _, p := range c.Properties {
				g.configPoints[model.Key{Device: d.ID, Property: p.ID}] = ch
			}
		}
	}
}

func (g *Gateway) SetConfig(version uint64, config model.Configuration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.indexConfig(version, config)
	g.publishSummary()
}
func (g *Gateway) Connection(session, state string) {
	g.mu.Lock()
	defer g.mu.Unlock()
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
	if g.session == "" || session != g.session || s.Timestamp < g.snapshotAt {
		return
	}
	g.snapshotAt = s.Timestamp
	g.trackSnapshot(s)
	status := s.Status
	v := &g.summary
	v.Devices, v.Connections, v.Properties = status.DeviceTotal, status.ConnectionTotal, status.PropertyTotal
	v.Config, v.Collection, v.Log = storageStatus(status.Storage.Config.Status), storageStatus(status.Storage.Collection.Status), storageStatus(status.Storage.Log.Status)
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
		if !ok || t.connections[p.channel] != "" || at <= t.recovered[p.channel] || at < p.at {
			continue
		}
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
