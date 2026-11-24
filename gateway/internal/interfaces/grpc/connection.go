package grpcclient

import (
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/internal/settings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
)

func Dial(address, caPath string, keepaliveInterval, timeout time.Duration) (*grpc.ClientConn, error) {
	tlsConfig, err := settings.ClientTLS(caPath, "", "")
	if err != nil {
		return nil, err
	}
	// 建立带 TLS 校验的 gRPC 客户端。空闲时也允许保活，并把收发消息上限设为 32 MiB。
	return grpc.NewClient(address, grpc.WithTransportCredentials(credentials.NewTLS(tlsConfig)),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: keepaliveInterval, Timeout: timeout, PermitWithoutStream: true}),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(32<<20), grpc.MaxCallSendMsgSize(32<<20)))
}
