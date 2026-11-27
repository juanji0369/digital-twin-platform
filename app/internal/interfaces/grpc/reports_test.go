package grpcapi

import (
	"crypto/sha256"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/connectivity"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/gatewayview"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestPriorityReceiptFollowsCurrentStreamDispatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sessions := connectivity.New(time.Second, func(string, string, string, any) {}, nil)
		sessions.Register("g", domain.View{}, sha256.Sum256([]byte("token")))
		open := func() *connectivity.Stream {
			t.Helper()
			stream, err := sessions.OpenStream(t.Context(), "g", "token", connectivity.PrioritySamples)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { sessions.CloseStream(stream) })
			return stream
		}
		stream := open()
		server := New(sessions, nil, nil)
		dispatched := 0
		sessions.Events.Samples.Subscribe(func(gatewayview.SampleBatch) { dispatched++ })
		report := &pb.CollectionReportReq{Timestamp: 1, Devices: []*pb.DeviceSamples{{
			DeviceId: "d", Samples: []*pb.ReportSample{{PropertyId: "p", Result: &pb.ReportSample_Value{Value: 42}}},
		}}}
		if err := server.acceptSamples(stream, report, false, func() error {
			if dispatched != 1 {
				t.Errorf("回执前应已分发批次，实际分发 %d 次", dispatched)
			}
			open()
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		err := server.acceptSamples(stream, report, false, func() error {
			t.Error("已替换的流仍发送了成功回执")
			return nil
		})
		if status.Code(err) != codes.Canceled || dispatched != 1 {
			t.Fatalf("已替换的流应拒收，返回 %v，累计分发 %d 次", err, dispatched)
		}
	})
}

func TestReplacedHistoricalStreamCannotEnqueueSamples(t *testing.T) {
	sessions := connectivity.New(time.Second, nil, nil)
	sessions.Register("g", domain.View{}, sha256.Sum256([]byte("token")))
	open := func() *connectivity.Stream {
		t.Helper()
		st, err := sessions.OpenStream(t.Context(), "g", "token", connectivity.HistoricalSamples)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { sessions.CloseStream(st) })
		return st
	}
	old, current := open(), open()
	received := 0
	sessions.Events.HistoricalSamples.Subscribe(func(gatewayview.SampleBatch) { received++ })
	server := New(sessions, nil, nil)
	report := &pb.CollectionReportReq{Timestamp: 1, Devices: []*pb.DeviceSamples{{
		DeviceId: "d", Samples: []*pb.ReportSample{{PropertyId: "p", Result: &pb.ReportSample_Value{Value: 42}}},
	}}}
	if err := server.acceptSamples(old, report, true, nil); status.Code(err) != codes.Canceled {
		t.Fatal(err)
	}
	if err := server.acceptSamples(current, report, true, nil); err != nil {
		t.Fatal(err)
	}
	if received != 1 {
		t.Fatalf("历史队列应只接收当前流，实际收到 %d 批", received)
	}
}
