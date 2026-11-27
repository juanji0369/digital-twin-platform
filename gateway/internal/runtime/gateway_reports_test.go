package runtime

import (
	"context"
	"errors"
	"testing"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/spool"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/status"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"google.golang.org/protobuf/proto"
)

type offline struct{}

func (offline) SendSamples(context.Context, *pb.CollectionReportReq) error {
	return errors.New("offline")
}
func (offline) SendPriority(context.Context, *pb.CollectionReportReq) error {
	return errors.New("offline")
}
func (offline) SendSnapshot(context.Context, *pb.StatusReportReq) error { return errors.New("offline") }
func TestOfflinePriorityBatchPreservesTimestampsAndVersion(t *testing.T) {
	ctx := t.Context()
	g := &Gateway{Reports: offline{}, Cache: spool.New(t.TempDir()), status: status.NewTracker(), samples: make(collection.Buffer), priority: make(collection.Buffer), closing: true}
	if err := g.Cache.Open(); err != nil {
		t.Fatal(err)
	}
	defer g.Cache.Close()
	point := drivers.Point{Version: 2, Device: "d", Property: model.Property{ID: "p", PriorityReport: true, ReportAllSamples: true}}
	g.accept(ctx, []drivers.Result{point.Result(11, 1, ""), point.Result(12, 2, ""), point.Result(11, 3, "")})
	g.reportPriority(ctx)
	if len(g.downgraded) != 1 {
		t.Fatal("重点批次未降级")
	}
	want := g.downgraded[0]
	g.reportSamples(ctx)
	id, raw, err := g.Cache.Head(ctx, spool.Samples)
	if err != nil || id == 0 {
		t.Fatal(id, err)
	}
	var got pb.CollectionReportReq
	if err = proto.Unmarshal(raw, &got); err != nil || !proto.Equal(want, &got) {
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
