package runtime

import (
	"context"
	"testing"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/configuration"
	grpcclient "github.com/yuzhiyi520/digital-twin-platform/gateway/internal/interfaces/grpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/status"

	"google.golang.org/grpc"
)

func TestNotificationDuringConfigSyncUsesNewEffectiveVersion(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	g := &Gateway{id: "g", configDir: t.TempDir(), deviceCtx: ctx,
		scheduler: scheduler.New(ctx, 1), timeout: time.Second, retry: time.Second, debounceDelay: time.Hour, status: status.NewTracker()}
	signal := make(chan struct{}, 1)
	requests := make(chan uint64)
	replies := make(chan uint64)
	read := func(ctx context.Context, q *pb.ConfigReq, _ ...grpc.CallOption) (*pb.ConfigResp, error) {
		select {
		case requests <- q.Version:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		select {
		case v := <-replies:
			return &pb.ConfigResp{BaseVersion: q.Version, Version: v, ReportInterval: 1000}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	client := grpcclient.Client{ID: g.id, Timeout: g.timeout, Runtime: g}
	done := make(chan struct{})
	go func() { defer close(done); client.SyncConfig(ctx, signal, read) }()
	defer func() { cancel(); <-done; g.scheduler.Wait() }()
	check := func(want uint64) {
		t.Helper()
		select {
		case got := <-requests:
			if got != want {
				t.Fatalf("request version %d, want %d", got, want)
			}
		case <-time.After(time.Second):
			t.Fatal("missing config request")
		}
	}
	signal <- struct{}{}
	check(0)
	signal <- struct{}{}
	replies <- 1
	check(1)
	if _, v, e := configuration.Load(g.configDir, g.id); e != nil || v != 1 {
		t.Fatalf("persisted version %d: %v", v, e)
	}
	replies <- 2
	signal <- struct{}{}
	check(2)
}
