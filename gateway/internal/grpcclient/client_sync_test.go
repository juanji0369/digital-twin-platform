package grpcclient_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	pb "github.com/juanji0369/digital-twin-platform/api/gatewayrpc"
	"github.com/juanji0369/digital-twin-platform/gateway/internal/configuration"
	"github.com/juanji0369/digital-twin-platform/gateway/internal/grpcclient"
	"github.com/juanji0369/digital-twin-platform/gateway/internal/runtime"
	"github.com/juanji0369/digital-twin-platform/gateway/internal/scheduler"

	"google.golang.org/grpc"
)

func TestNotificationDuringConfigSyncUsesNewEffectiveVersion(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	const id = "g"
	dir := t.TempDir()
	tasks := scheduler.New(ctx, 1)
	g := runtime.New(ctx, runtime.Options{
		ID: id, ConfigDir: dir, Retry: time.Second, DebounceDelay: time.Hour,
	}, tasks, nil)
	g.Reports = discardSnapshots{}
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

type discardSnapshots struct{ runtime.ReportSender }

func (discardSnapshots) SendSnapshot(context.Context, *pb.StatusReportReq) error { return nil }

func TestMissingBaselineFetchesFullConfigInSameSync(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	tasks := scheduler.New(ctx, 1)
	defer func() { cancel(); tasks.Wait() }()
	dir := t.TempDir()
	g := runtime.New(ctx, runtime.Options{ID: "g", ConfigDir: dir, DebounceDelay: time.Hour}, tasks, nil)
	g.Reports = discardSnapshots{}
	if err := g.ApplyConfig(ctx, configuration.Empty("g"), 3); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "version")); err != nil {
		t.Fatal(err)
	}
	var versions []uint64
	read := func(_ context.Context, q *pb.ConfigReq, _ ...grpc.CallOption) (*pb.ConfigResp, error) {
		versions = append(versions, q.Version)
		response := &pb.ConfigResp{BaseVersion: q.Version, Version: 4, ReportInterval: 1000}
		if q.Version == 3 {
			response.Ignore = []string{"device"}
		}
		return response, nil
	}
	client := grpcclient.Client{Runtime: g, ID: "g", Timeout: time.Second}
	signal := make(chan struct{}, 1)
	signal <- struct{}{}
	done := make(chan struct{})
	go func() { defer close(done); client.SyncConfig(ctx, signal, nil, read) }()
	deadline := time.Now().Add(time.Second)
	for g.Version() != 4 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	if g.Version() != 4 || !slices.Equal(versions, []uint64{3, 0}) {
		t.Fatalf("version %d, requests %v", g.Version(), versions)
	}
}
