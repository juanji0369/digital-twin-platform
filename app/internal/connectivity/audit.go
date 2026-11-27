package connectivity

import (
	"context"
	"errors"
	"io"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type PublishEvent func(kind, gateway, device string, details any)

func ErrorCode(err error) codes.Code {
	switch {
	case err == nil, errors.Is(err, io.EOF):
		return codes.OK
	case errors.Is(err, ErrGatewayOffline):
		return codes.Unavailable
	case errors.Is(err, context.Canceled):
		return codes.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return codes.DeadlineExceeded
	default:
		return status.Code(err)
	}
}
func (s *Service) Record(kind, gateway, device string, details any) {
	if s.publish != nil {
		s.publish(kind, gateway, device, details)
	}
}
