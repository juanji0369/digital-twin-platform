package grpcapi

import (
	"context"
	"crypto/sha256"
	"io"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/connectivity"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/gatewayview"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

type sampleInputStream struct {
	grpc.ServerStream
	ctx      context.Context
	batches  []*pb.CollectionReportReq
	response *emptypb.Empty
}

func (s *sampleInputStream) Context() context.Context     { return s.ctx }
func (s *sampleInputStream) SendHeader(metadata.MD) error { return nil }
func (s *sampleInputStream) Recv() (*pb.CollectionReportReq, error) {
	if len(s.batches) == 0 {
		return nil, io.EOF
	}
	batch := s.batches[0]
	s.batches = s.batches[1:]
	return batch, nil
}
func (s *sampleInputStream) SendAndClose(response *emptypb.Empty) error {
	s.response = response
	return nil
}

func TestSampleStreamsContinueAfterMalformedBatch(t *testing.T) {
	for _, method := range []connectivity.Method{connectivity.Samples, connectivity.HistoricalSamples} {
		t.Run(string(method), func(t *testing.T) {
			sessions := connectivity.New(time.Second, nil, nil)
			sessions.Register("g", domain.View{}, sha256.Sum256([]byte("token")))
			server := New(sessions, nil, nil)
			report := server.ReportSamples
			expected, other := &sessions.Events.Samples, &sessions.Events.HistoricalSamples
			if method == connectivity.HistoricalSamples {
				report = server.ReportHistoricalSamples
				expected, other = other, expected
			}
			var received []uint64
			expected.Subscribe(func(b gatewayview.SampleBatch) { received = append(received, b.Timestamp) })
			other.Subscribe(func(gatewayview.SampleBatch) { t.Error("批次分发到了错误的订阅者") })

			group := &pb.DeviceSamples{DeviceId: "d", Samples: []*pb.ReportSample{{PropertyId: "p", Result: &pb.ReportSample_Value{Value: 1}}}}
			stream := &sampleInputStream{
				ctx: metadata.NewIncomingContext(t.Context(), metadata.Pairs("gateway-id", "g", "gateway-token", "token")),
				batches: []*pb.CollectionReportReq{
					{Timestamp: 1, Devices: []*pb.DeviceSamples{group}},
					{Timestamp: 2, Devices: []*pb.DeviceSamples{group, group}},
					{Timestamp: 3},
					{Timestamp: 4, Devices: []*pb.DeviceSamples{group}},
				},
			}
			if err := report(stream); err != nil || stream.response == nil || !slices.Equal(received, []uint64{1, 4}) {
				t.Fatalf("收到批次 %v，最终响应 %v，流错误 %v", received, stream.response, err)
			}
		})
	}
}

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
