package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/juanji0369/digital-twin-platform/api/gatewayrpc"
	"github.com/juanji0369/digital-twin-platform/gateway/internal/collection"
	"github.com/juanji0369/digital-twin-platform/gateway/internal/scheduler"
	"github.com/juanji0369/digital-twin-platform/gateway/internal/spool"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type offline struct{}

func (offline) SendSamples(context.Context, *pb.CollectionReportReq) error {
	return errors.New("offline")
}

func (offline) FinishSamples(context.Context, []*pb.CollectionReportReq) error {
	return errors.New("offline")
}

func (offline) SendPriority(context.Context, *pb.CollectionReportReq) error {
	return errors.New("offline")
}

func (offline) SendSnapshot(context.Context, *pb.StatusReportReq) error { return errors.New("offline") }

func TestOfflinePriorityBatchPreservesTimestampsAndVersion(t *testing.T) {
	ctx := t.Context()
	g := &sampleReporter{Reports: offline{}, closing: true}
	written := make(chan error, 1)
	g.Cache = spool.New(t.Context(), t.TempDir(), func(_ spool.Queue, _ int, err error) { written <- err })
	if err := g.Cache.Open(); err != nil {
		t.Fatal(err)
	}
	defer g.Cache.Close(t.Context())
	point := collection.Point{SampleMeta: collection.SampleMeta{RequestID: "read", Version: 2, PriorityReport: true, ReportAllSamples: true}, DeviceID: "d", PropertyID: "p"}
	g.accept(ctx, []collection.Result{point.Result(11, 1, ""), point.Result(12, 2, ""), point.Result(11, 3, "")})
	g.reportPriority(ctx)
	g.reportSamples(ctx)
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	entries, err := g.Cache.ReadBatch(ctx, spool.Samples, nil)
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	var got pb.CollectionReportReq
	if err = proto.Unmarshal(entries[0].Data, &got); err != nil {
		t.Fatal(err, &got)
	}
	values := map[uint64]float32{}
	for _, p := range got.Devices[0].Samples {
		values[p.GetTimestamp()] = p.GetValue()
	}
	if got.Version != 2 || len(values) != 2 || values[11] != 3 || values[12] != 2 {
		t.Fatal(&got)
	}
}

type waitingPrioritySender struct {
	offline
	sent chan *pb.CollectionReportReq
	ack  chan struct{}
}

func (s waitingPrioritySender) SendPriority(ctx context.Context, r *pb.CollectionReportReq) error {
	select {
	case s.sent <- r:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-s.ack:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestPriorityWakesOnArrivalAndDrainsAfterReceipt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		tasks := scheduler.New(ctx, 1)
		defer func() { cancel(); tasks.Wait() }()
		sender := waitingPrioritySender{sent: make(chan *pb.CollectionReportReq, 4), ack: make(chan struct{}, 4)}
		g := &sampleReporter{scheduler: tasks, Reports: sender}
		point := collection.Point{SampleMeta: collection.SampleMeta{Version: 1, PriorityReport: true}, DeviceID: "d", PropertyID: "p"}
		start := time.Now()
		g.accept(ctx, []collection.Result{point.Result(1, 1, "")})
		synctest.Wait()
		if len(sender.sent) != 1 {
			t.Fatal("首个重点样点应立即发送")
		}
		first := <-sender.sent
		point.Version = 2
		g.accept(ctx, []collection.Result{point.Result(3, 2, ""), point.Result(2, 1, ""), point.Result(3, 4, "")})
		point.Version = 3
		g.accept(ctx, []collection.Result{point.Result(4, 5, "")})
		synctest.Wait()
		if len(sender.sent) != 0 {
			t.Fatal("上一轮仍在等待回执")
		}
		sender.ack <- struct{}{}
		synctest.Wait()
		if len(sender.sent) != 1 {
			t.Fatal("回执后应立即开始下一轮")
		}
		second := <-sender.sent
		if first.Version != 1 || second.Version != 2 || len(second.Devices[0].Samples) != 1 || second.Devices[0].Samples[0].GetTimestamp() != 3 || second.Devices[0].Samples[0].GetValue() != 4 {
			t.Fatal(first, second)
		}
		sender.ack <- struct{}{}
		synctest.Wait()
		if len(sender.sent) != 1 || (<-sender.sent).Version != 3 || time.Now() != start {
			t.Fatal("积压的不同版本应在当前时刻分别发送")
		}
		sender.ack <- struct{}{}
		synctest.Wait()
	})
}

type tailResponse struct {
	offline
	err     error
	reports []*pb.CollectionReportReq
	calls   int
}

func (s *tailResponse) FinishSamples(_ context.Context, tail []*pb.CollectionReportReq) error {
	s.calls++
	s.reports = append(s.reports, tail...)
	return s.err
}

func TestDrainSkipsSampleStreamWhenTailIsEmpty(t *testing.T) {
	g := New(t.Context(), Options{BusinessDir: t.TempDir()}, scheduler.New(t.Context(), 1), nil)
	sender := &tailResponse{}
	g.Reports = sender
	if err := g.Drain(t.Context(), t.Context()); err != nil || sender.calls != 0 {
		t.Fatalf("空尾批调用普通流收尾 %d 次，排空错误 %v", sender.calls, err)
	}
}

func TestDrainDeliversOrPersistsWholeTail(t *testing.T) {
	for _, tc := range []struct {
		name       string
		response   error
		openCache  bool
		wantCached int
		wantErr    error
	}{
		{name: "confirmed", openCache: true},
		{name: "RPC failed", response: grpcstatus.Error(codes.InvalidArgument, "stream rejected"), openCache: true, wantCached: 2},
		{name: "lost reply", response: context.DeadlineExceeded, openCache: true, wantCached: 2},
		{name: "cache unavailable", response: context.DeadlineExceeded, wantErr: spool.ErrNotOpen},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			g := New(t.Context(), Options{BusinessDir: dir}, scheduler.New(t.Context(), 1), nil)
			if tc.openCache {
				if err := g.Cache.Open(); err != nil {
					t.Fatal(err)
				}
			}
			sender := &tailResponse{err: tc.response}
			g.Reports = sender
			first := collection.Point{Version: 2, DeviceID: "d", PropertyID: "p", PriorityReport: true}
			g.priority.Add(first.Result(17, 1, ""))
			p := collection.Point{SampleMeta: collection.SampleMeta{Version: 3, ReportAllSamples: true}, DeviceID: "d", PropertyID: "p"}
			g.accept(t.Context(), []collection.Result{p.Result(21, 2, ""), p.Result(22, 3, "")})
			err := g.Drain(t.Context(), t.Context())
			if !errors.Is(err, tc.wantErr) {
				t.Fatal(err)
			}
			if tc.wantErr != nil && !strings.Contains(err.Error(), "2 批、3 个样点") {
				t.Fatal("丢失计数", err)
			}
			if len(sender.reports) != 2 || sender.reports[0].Version != 2 || sender.reports[0].Devices[0].Samples[0].GetTimestamp() != 17 || sender.reports[1].Version != 3 {
				t.Fatal(sender.reports)
			}
			store := spool.New(t.Context(), dir, func(spool.Queue, int, error) {})
			if err := store.Open(); err != nil {
				t.Fatal(err)
			}
			defer store.Close(t.Context())
			rows, err := store.ReadBatch(t.Context(), spool.Samples, nil)
			if err != nil || len(rows) != tc.wantCached {
				t.Fatal(rows, err)
			}
			for i, row := range rows {
				var got pb.CollectionReportReq
				if err := proto.Unmarshal(row.Data, &got); err != nil || !proto.Equal(sender.reports[i], &got) {
					t.Fatal(i, err, &got)
				}
			}
		})
	}
}

func TestDowngradeMergesByPointVersionAndTimestamp(t *testing.T) {
	r := sampleReporter{Reports: offline{}, closing: true}
	point := collection.Point{DeviceID: "d", PropertyID: "p", Version: 3}
	r.samples.Add(point.Result(30, 30, ""))
	r.priority.Add(point.Result(29, 29, ""))
	point.Version = 2
	r.priority.Add(point.Result(31, 31, ""))
	point.PropertyID = "all"
	point.ReportAllSamples = true
	r.samples.Add(point.Result(5, 1, ""))
	r.priority.Add(point.Result(5, 2, ""))
	r.priority.Add(point.Result(6, 3, ""))
	r.reportPriority(t.Context())
	reports := r.takeSampleReports()
	if len(reports) != 2 || reports[0].Version != 2 || reports[1].Version != 3 {
		t.Fatal(reports)
	}
	samples := reports[0].Devices[0].Samples
	if len(samples) != 3 || samples[0].GetValue() != 2 || samples[1].GetValue() != 31 || samples[2].GetValue() != 3 {
		t.Fatal(samples)
	}
	samples = reports[1].Devices[0].Samples
	if len(samples) != 1 || samples[0].GetValue() != 30 {
		t.Fatal(samples)
	}
}
