package grpcclient

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/spool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
)

type priorityTestClient struct {
	pb.GatewayServiceClient
	stream *priorityTestStream
}

func (c priorityTestClient) ReportPrioritySamples(ctx context.Context, _ ...grpc.CallOption) (pb.GatewayService_ReportPrioritySamplesClient, error) {
	c.stream.ctx = ctx
	return c.stream, nil
}

type priorityTestStream struct {
	pb.GatewayService_ReportPrioritySamplesClient
	ctx      context.Context
	sent     chan string
	receipts chan string
}

func (*priorityTestStream) Header() (metadata.MD, error) { return nil, nil }
func (s *priorityTestStream) Send(r *pb.PrioritySampleReport) error {
	select {
	case s.sent <- r.BatchId:
		return nil
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}
func (s *priorityTestStream) Recv() (*pb.PrioritySampleReceipt, error) {
	select {
	case id := <-s.receipts:
		return &pb.PrioritySampleReceipt{BatchId: id}, nil
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	}
}

func TestPriorityTimeoutAndLateReceipt(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stream := &priorityTestStream{sent: make(chan string, 1), receipts: make(chan string, 2)}
	client := Client{Timeout: 100 * time.Millisecond}
	done := make(chan struct{})
	go func() {
		defer close(done)
		client.priorityStream(ctx, priorityTestClient{stream: stream})
	}()
	defer func() { cancel(); <-done }()
	send := func() error { return client.SendPriority(ctx, &pb.CollectionReportReq{}) }
	// 第一个批次已送达，但 App 的回执晚于等待期限。
	var err error
	for ctx.Err() == nil {
		err = send()
		if !errors.Is(err, errUnavailable) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("等待回执返回 %v", err)
	}
	first := <-stream.sent
	result := make(chan error, 1)
	go func() { result <- send() }()
	var second string
	select {
	case second = <-stream.sent:
	case <-ctx.Done():
		t.Fatal("第二个批次没有在原流上发送")
	}
	if first == second {
		t.Fatal("两个批次使用同一标识")
	}
	stream.receipts <- first
	select {
	case err := <-result:
		t.Fatalf("旧回执提前确认了新批次: %v", err)
	case <-time.After(10 * time.Millisecond):
	}
	stream.receipts <- second
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

type replayRuntime struct{ Runtime }

func (replayRuntime) CacheResult(string, error) {}

type failingReplayStream struct {
	grpc.ClientStreamingClient[pb.CollectionReportReq, emptypb.Empty]
	ctx  context.Context
	sent []uint64
}

func (*failingReplayStream) Header() (metadata.MD, error) { return nil, nil }
func (s *failingReplayStream) RecvMsg(any) error          { <-s.ctx.Done(); return s.ctx.Err() }
func (s *failingReplayStream) Send(r *pb.CollectionReportReq) error {
	s.sent = append(s.sent, r.Timestamp)
	if r.Timestamp == 2 {
		return io.ErrClosedPipe
	}
	return nil
}

func TestReplayRetainsFailedEntryAndRemainingBatch(t *testing.T) {
	writes := make(chan error, 3)
	store := spool.New(t.Context(), t.TempDir(), func(_ spool.Queue, _ int, err error) { writes <- err })
	if err := store.Open(); err != nil {
		t.Fatal(err)
	}
	defer store.Close(t.Context())
	for ts := uint64(1); ts <= 3; ts++ {
		store.Enqueue(spool.Samples, &pb.CollectionReportReq{Timestamp: ts})
		if err := <-writes; err != nil {
			t.Fatal(err)
		}
	}
	stream := &failingReplayStream{}
	open := func(ctx context.Context, _ ...grpc.CallOption) (grpc.ClientStreamingClient[pb.CollectionReportReq, emptypb.Empty], error) {
		stream.ctx = ctx
		return stream, nil
	}
	client := &Client{Cache: store, Runtime: replayRuntime{}, Timeout: time.Second}
	err := historical(t.Context(), client, open, spool.Samples)
	if !errors.Is(err, io.ErrClosedPipe) || !slices.Equal(stream.sent, []uint64{1, 2}) {
		t.Fatal(err, stream.sent)
	}
	rows, err := store.ReadBatch(t.Context(), spool.Samples, nil)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	for i, row := range rows {
		var r pb.CollectionReportReq
		if err := proto.Unmarshal(row.Data, &r); err != nil || r.Timestamp != uint64(i+2) {
			t.Fatal(&r, err)
		}
	}
}
