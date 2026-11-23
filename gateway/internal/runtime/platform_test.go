package runtime

import (
	"context"

	"testing"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"

	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
)

func TestConfigSyncInvalidatesWaitingRequestButFinishesCommittedRound(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	dir := t.TempDir()
	cfg, version, err := loadConfig(dir, "g")
	if err != nil {
		t.Fatal(err)
	}
	g := &Gateway{id: "g", config: cfg, version: version, configDir: dir, life: ctx, deviceCtx: ctx,
		scheduler: scheduler.New(ctx, 1), timeout: 3 * time.Second, retry: 10 * time.Millisecond, debounceDelay: time.Hour,
		configFaults: map[string]string{}}
	messages := make(chan *pb.GatewayMessage, 8)
	s := wire.New[*pb.GatewayMessage, *pb.AppMessage](ctx, func(m *pb.GatewayMessage) error { messages <- m; return nil })
	u := &syncSignal{wake: make(chan struct{}, 1)}
	done := make(chan struct{})
	go func() { defer close(done); g.sync(s, u) }()
	defer func() { cancel(); <-done; g.scheduler.Wait() }()
	request := func(base uint64, previous string) *pb.GatewayMessage {
		t.Helper()
		select {
		case m := <-messages:
			if m.GetConfigReq() == nil || m.GetConfigReq().GetVersion() != base || m.RequestId == previous {
				t.Fatalf("request %v did not use version %d and new requestId", m, base)
			}
			return m
		case <-time.After(2 * time.Second):
			t.Fatal("gateway did not request configuration")
			return nil
		}
	}
	respond := func(m *pb.GatewayMessage, version uint64) {
		s.Resolve(&pb.AppMessage{RequestId: m.RequestId, Body: &pb.AppMessage_ConfigResp{
			ConfigResp: &pb.ConfigResp{Timestamp: model.Now(), BaseVersion: m.GetConfigReq().GetVersion(), Version: version, ReportInterval: 2000}}})
	}
	initial := request(0, "")
	g.notice(u, 2)
	latest := request(0, initial.RequestId)
	respond(initial, 1)
	if _, disk, e := loadConfig(dir, "g"); e != nil || disk != 0 {
		t.Fatalf("stale response persisted version %d: %v", disk, e)
	}

	g.configMu.Lock()
	locked := true
	defer func() {
		if locked {
			g.configMu.Unlock()
		}
	}()
	respond(latest, 2)
	for i := 0; i < 100; i++ {
		g.mu.Lock()
		applying := g.request != nil && g.request.applying
		g.mu.Unlock()
		if applying {
			break
		}
		if i == 99 {
			t.Fatal("round did not start applying")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if g.snapshot().Version != 0 {
		t.Fatal("version exposed before config was applied")
	}
	g.notice(u, 3)
	g.configMu.Unlock()
	locked = false
	next := request(2, latest.RequestId)
	respond(next, 3)
	for i := 0; i < 100; i++ {
		if g.snapshot().Version == 3 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("latest notification did not finish after the committed round")
}
