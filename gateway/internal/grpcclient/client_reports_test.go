package grpcclient

import (
	"context"
	"errors"
	"testing"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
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
