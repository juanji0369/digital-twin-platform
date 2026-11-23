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
	return grpc.NewClient(address, grpc.WithTransportCredentials(credentials.NewTLS(tlsConfig)),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: keepaliveInterval, Timeout: timeout, PermitWithoutStream: true}),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(32<<20), grpc.MaxCallSendMsgSize(32<<20)))
}
