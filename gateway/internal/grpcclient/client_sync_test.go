package grpcclient_test

import (
	"context"
	"testing"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/configuration"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/grpcclient"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/runtime"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"

	"google.golang.org/grpc"
)

func TestNotificationDuringConfigSyncUsesNewEffectiveVersion(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	const id = "g"
	dir := t.TempDir()
	tasks := scheduler.New(ctx, 1)
	g := runtime.New(ctx, runtime.Options{
		ID: id, ConfigDir: dir, Timeout: time.Second, Retry: time.Second, DebounceDelay: time.Hour,
	}, tasks, nil)
	targets := make(chan uint64, 1)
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
	client := grpcclient.Client{ID: id, Timeout: time.Second, Runtime: g}
	done := make(chan struct{})
	go func() { defer close(done); client.SyncConfig(ctx, signal, targets, read) }()
	defer func() { cancel(); <-done; tasks.Wait() }()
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
	targets <- 2
	replies <- 1
	check(1)
	if _, v, e := configuration.Load(dir, id); e != nil || v != 1 {
		t.Fatalf("persisted version %d: %v", v, e)
	}
	targets <- 2
	replies <- 2
	select {
	case v := <-requests:
		t.Fatalf("目标已生效仍在拉取: %d", v)
	case <-time.After(30 * time.Millisecond):
	}
	signal <- struct{}{}
	check(2)
}
