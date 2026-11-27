package gatewayview

import (
	"context"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/messaging"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type SampleBatch struct {
	Gateway            *Gateway
	Version, Timestamp uint64
	Samples            []model.Sample
}

type SnapshotReport struct {
	Context  context.Context
	Gateway  *Gateway
	Snapshot model.Snapshot
}

type DiagnosticLog struct {
	Gateway   string
	Timestamp uint64
	Line      string
}

type SessionChange struct {
	Gateway        *Gateway
	Session, State string
}

type PublishedScales struct {
	GatewayID string
	Scales    map[model.Key]float64
}

// GatewayEvents 在接入时按顺序分发；浏览器筛选、发送及审计写库由各自订阅者异步执行。
type GatewayEvents struct {
	HistoricalSamples   messaging.Topic[SampleBatch]
	HistoricalSnapshots messaging.Topic[SnapshotReport]
	Diagnostics         messaging.Topic[DiagnosticLog]
	Samples             messaging.Topic[SampleBatch]
	Snapshots           messaging.Topic[SnapshotReport]
	Sessions            messaging.Topic[SessionChange]
	Summaries           messaging.Topic[SummaryRow]
	Scales              messaging.Topic[PublishedScales]
	Removed             messaging.Topic[string]
	Changes             messaging.Topic[StateDelta]
}

func (e *GatewayEvents) TrackState() {
	e.Samples.Subscribe(func(b SampleBatch) { b.Gateway.applySamples(b.Version, b.Timestamp, b.Samples) })
	e.Snapshots.Subscribe(func(r SnapshotReport) { r.Gateway.applyRuntime(r.Snapshot) })
	e.Sessions.Subscribe(func(c SessionChange) { c.Gateway.Connection(c.Session, c.State) })
}

func (h *Hub) SubscribeEvents(e *GatewayEvents) {
	e.Samples.Subscribe(func(b SampleBatch) { h.enqueue(func() { h.samples(b.Gateway.id, b.Timestamp, b.Samples) }) })
	e.Summaries.Subscribe(func(r SummaryRow) { h.enqueue(func() { h.change(r) }) })
	e.Scales.Subscribe(func(c PublishedScales) { h.enqueue(func() { h.setScales(c.GatewayID, c.Scales) }) })
	e.Removed.Subscribe(func(id string) { h.runInOrder(func() { h.remove(id) }) })
}
