package grpcclient

import (
	"context"
	"errors"
	"io"
	"testing"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/emptypb"
)

type versionClient struct {
	pb.GatewayServiceClient
	stream *versionStream
}

func (c versionClient) WatchConfigVersion(context.Context, *emptypb.Empty, ...grpc.CallOption) (pb.GatewayService_WatchConfigVersionClient, error) {
	return c.stream, nil
}

type versionStream struct {
	pb.GatewayService_WatchConfigVersionClient
	versions []uint64
}

func (*versionStream) Header() (metadata.MD, error) { return nil, nil }

func (s *versionStream) Recv() (*pb.ConfigVersionNotification, error) {
	if len(s.versions) == 0 {
		return nil, io.EOF
	}
	version := s.versions[0]
	s.versions = s.versions[1:]
	return &pb.ConfigVersionNotification{Version: version}, nil
}

func TestWatchVersionKeepsLatestTarget(t *testing.T) {
	client := Client{}
	rpc := versionClient{stream: &versionStream{versions: []uint64{1, 2, 3, 3, 2}}}
	targets := make(chan uint64, 1)
	ready := 0
	if err := client.watchVersion(t.Context(), rpc, func() { ready++ }, targets); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if ready != 1 {
		t.Fatalf("接入同步次数 %d", ready)
	}
	if v := <-targets; v != 3 {
		t.Fatalf("目标版本 %d", v)
	}
}
