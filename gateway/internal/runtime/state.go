package runtime

import (
	"context"
	"log/slog"
	"sort"
	"strings"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (g *Gateway) setConnection(id string, co *connection, device, code string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.active[id] != co || co.ctx.Err() != nil {
		return
	}
	old, exists := g.issues[id]
	if code == "OK" {
		if !exists {
			return
		}
		delete(g.issues, id)
	} else {
		if exists && old.Status == code {
			return
		}
		g.issues[id] = model.Issue{DeviceID: device, CommunicationID: id, State: model.State{Status: code, Timestamp: model.Now()}}
	}
	g.changedLocked()
}

func (g *Gateway) storageResult(config bool, operation, code string, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	faults, state := g.collectionFaults, &g.storage.Collection
	if config {
		faults, state = g.configFaults, &g.storage.Config
	}
	if err != nil {
		faults[operation] = code
		slog.Error("网关存储操作失败", "operation", operation, "error", err)
	} else {
		delete(faults, operation)
	}
	if len(faults) > 0 {
		if faults[operation] == "" {
			for _, existing := range faults {
				if existing == state.Status {
					return
				}
			}
			keys := make([]string, 0, len(faults))
			for key := range faults {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			code = faults[keys[0]]
		}
	} else if len(faults) == 0 {
		code = "OK"
	}
	if state.Status != code {
		*state = model.State{Status: code, Timestamp: model.Now()}
		g.changedLocked()
	}
}

func (g *Gateway) snapshot() model.Snapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.applying {
		s := g.beforeApply
		s.Timestamp = model.Now()
		return s
	}
	return g.snapshotLocked()
}

func (g *Gateway) snapshotLocked() model.Snapshot {
	s := model.Snapshot{Timestamp: model.Now(), Version: g.version, Status: model.Runtime{
		DeviceTotal: g.deviceTotal, ConnectionTotal: g.connectionTotal, PropertyTotal: g.propertyTotal,
		ConnectionIssues: make([]model.Issue, 0, len(g.issues)), Storage: g.storage}}
	for _, issue := range g.issues {
		s.Status.ConnectionIssues = append(s.Status.ConnectionIssues, issue)
	}
	sort.Slice(s.Status.ConnectionIssues, func(i, j int) bool {
		return s.Status.ConnectionIssues[i].CommunicationID < s.Status.ConnectionIssues[j].CommunicationID
	})
	return s
}

func (g *Gateway) changedLocked() {
	g.dirty = true
	if g.closing || g.applying || g.debounce {
		return
	}
	g.debounce = true
	g.debounceVersion++
	version := g.debounceVersion
	g.scheduler.Schedule(scheduler.Task{ID: "state.debounce", Run: func(context.Context) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if !g.debounce || version != g.debounceVersion {
			return
		}
		g.debounce = false
		if g.applying {
			return
		}
		g.takeSnapshotLocked()
	}}, g.debounceDelay)
}

func (g *Gateway) streamReady() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.applying {
		g.streamSnapshot = true
		return
	}
	g.debounce = false
	g.scheduler.Remove("state.debounce")
	g.takeSnapshotLocked()
}

func (g *Gateway) takeSnapshotLocked() {
	g.dirty = false
	g.streamSnapshot = false
	snapshot := g.snapshotLocked()
	if snapshot.Timestamp <= g.lastSnapshot {
		snapshot.Timestamp = g.lastSnapshot + 1
	}
	g.lastSnapshot = snapshot.Timestamp
	if len(g.pending) == g.stateCapacity {
		slog.Warn("网关状态队列已满", "discardedAt", g.pending[0].Timestamp)
		copy(g.pending, g.pending[1:])
		g.pending = g.pending[:len(g.pending)-1]
	}
	g.pending = append(g.pending, snapshot)
	if !g.sending && !g.closing {
		g.sending = true
		g.scheduler.Schedule(scheduler.Task{ID: "state.report", Run: g.sendStates}, 0)
	}
}

func (g *Gateway) sendStates(ctx context.Context) {
	for {
		g.mu.Lock()
		if ctx.Err() != nil || len(g.pending) == 0 || g.closing {
			g.sending = false
			g.mu.Unlock()
			return
		}
		s := g.pending[0]
		g.pending[0] = model.Snapshot{}
		g.pending = g.pending[1:]
		g.mu.Unlock()
		g.reportState(ctx, s)
	}
}

func (g *Gateway) reportState(parent context.Context, s model.Snapshot) {
	id := model.ID()
	client := g.currentStream()
	err := status.Error(codes.Unavailable, "网关离线")
	if client != nil {
		ctx, cancel := context.WithTimeout(parent, g.timeout)
		response, e := client.Call(ctx, &pb.GatewayMessage{RequestId: id, Body: &pb.GatewayMessage_StatusReportReq{
			StatusReportReq: &pb.StatusReportReq{GatewayId: g.id, Timestamp: s.Timestamp, Version: s.Version, Status: wire.Runtime(s.Status)}}})
		cancel()
		err = e
		if err == nil && response.GetReportResp() == nil {
			err = status.Error(codes.Internal, "确认响应无效")
		}
	}
	r := records.StatusRecord{ID: model.ID(), OccurredAt: s.Timestamp, Version: s.Version, Issues: s.Status.ConnectionIssues,
		RequestID: id, CompletedAt: model.Now(), Success: err == nil, Storage: map[string]model.State{}}
	if err != nil {
		r.FailureReason = strings.TrimSpace(err.Error())
		slog.Warn("网关状态上报失败", "request", id, "reason", r.FailureReason)
	}
	if s.Status.Storage.Config.Status != "OK" {
		r.Storage["configDatabase"] = s.Status.Storage.Config
	}
	if s.Status.Storage.Collection.Status != "OK" {
		r.Storage["collectionDatabase"] = s.Status.Storage.Collection
	}
	select {
	case g.statusQueue <- r:
	case <-parent.Done():
		// 退出取消发送时仍尽量保存已尝试快照，排空由写入协程负责。
		select {
		case g.statusQueue <- r:
		default:
			slog.Error("退出时状态历史队列已满", "request", id)
		}
	}
}

func (g *Gateway) finishStates(ctx context.Context) {
	g.mu.Lock()
	if g.dirty {
		g.takeSnapshotLocked()
	}
	items := g.pending
	g.pending = nil
	g.mu.Unlock()
	for _, s := range items {
		g.reportState(ctx, s)
	}
}
