package grpcapi

import (
	"context"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/connectivity"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/gatewayview"
)

type ReadConfiguration func(context.Context, string, uint64) (domain.Delta, error)

type Server struct {
	pb.UnimplementedGatewayServiceServer
	sessions   *connectivity.Service
	readConfig ReadConfiguration
	receiver   *gatewayview.Receiver
}

func New(sessions *connectivity.Service, readConfig ReadConfiguration, receiver *gatewayview.Receiver) *Server {
	return &Server{sessions: sessions, readConfig: readConfig, receiver: receiver}
}
