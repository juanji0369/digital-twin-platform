package grpcclient

import (
	"context"
	"log/slog"
	"sync"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"

	"google.golang.org/grpc/metadata"
)

type Runtime interface {
	CurrentConfig() (model.Configuration, uint64)
	ApplyConfig(context.Context, model.Configuration, uint64) error
	Snapshot() model.Snapshot
	SetSampleStream(chan collection.Batch)
	SetStatusStream(chan model.Snapshot) model.Snapshot
}

type Client struct {
	ID, LogDir     string
	Retry, Timeout time.Duration
	StateCapacity  int
	Scheduler      *scheduler.Scheduler
	Runtime        Runtime
	Store          func() *records.Store
	LogRead        func(string)
}

func (g *Client) Run(ctx context.Context, c pb.GatewayServiceClient, token string) {
	ctx = metadata.AppendToOutgoingContext(ctx, "gateway-id", g.ID, "gateway-token", token)
	syncNow := make(chan struct{}, 1)
	wake := func() {
		select {
		case syncNow <- struct{}{}:
		default:
		}
	}
	wake()
	g.Scheduler.Schedule(scheduler.Task{ID: "config.sync", Interval: 30 * time.Second, Run: func(context.Context) { wake() }}, 30*time.Second)
	defer g.Scheduler.Remove("config.sync")
	var wg sync.WaitGroup
	wg.Go(func() { g.SyncConfig(ctx, syncNow, c.GetConfigDelta) })
	reconnect := func(open func(context.Context) error) {
		wg.Go(func() {
			for ctx.Err() == nil {
				child, cancel := context.WithCancel(ctx)
				err := open(child)
				cancel()
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					slog.Warn("网关业务流结束", "error", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(g.Retry):
				}
			}
		})
	}
	reconnect(func(ctx context.Context) error { return g.watchVersion(ctx, c, wake) })
	reconnect(func(ctx context.Context) error { return g.reportSamples(ctx, c) })
	reconnect(func(ctx context.Context) error { return g.syncStatus(ctx, c) })
	reconnect(func(ctx context.Context) error { return g.queryHistory(ctx, c) })
	reconnect(func(ctx context.Context) error { return g.accessLogFiles(ctx, c) })
	wg.Wait()
}
