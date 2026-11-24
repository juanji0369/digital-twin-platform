package grpcclient

import (
	"context"
	"errors"
	"io"
	"testing"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/emptypb"
)

type versionRuntime struct {
	Runtime
	version uint64
}

func (r versionRuntime) CurrentConfig() (model.Configuration, uint64) {
	return model.Configuration{}, r.version
}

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

func TestWatchVersionWakesWhenVersionDiffers(t *testing.T) {
	for _, tt := range []struct {
		name    string
		version uint64
		wakes   int
	}{
		{name: "lower", version: 7, wakes: 2},
		{name: "equal", version: 10, wakes: 1},
		{name: "higher", version: 11, wakes: 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := Client{Runtime: versionRuntime{version: 10}}
			rpc := versionClient{stream: &versionStream{versions: []uint64{tt.version}}}
			wakes := 0
			if err := client.watchVersion(t.Context(), rpc, func() { wakes++ }); !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			// 通知流就绪时先唤醒一次。
			if wakes != tt.wakes {
				t.Fatalf("got %d wakes, want %d", wakes, tt.wakes)
			}
		})
	}
}
