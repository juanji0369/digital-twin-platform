package grpcapi

import (
	"context"
	"crypto/sha256"
	"net"
	"testing"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/connectivity"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"
)

type pausedAudit struct {
	started chan struct{}
	resume  chan struct{}
}

func (a *pausedAudit) Snapshot(ctx context.Context, _ string, _ model.Snapshot) error {
	close(a.started)
	select {
	case <-a.resume:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (*pausedAudit) Local(context.Context, string, string, any) error {
	return nil
}

func TestHistoryResponseWhileStatusAuditIsPending(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	audit := &pausedAudit{started: make(chan struct{}), resume: make(chan struct{})}
	sessions := connectivity.New(time.Second)
	sessions.Register("g", domain.View{}, sha256.Sum256([]byte("test-token")))
	view := sessions.View("g")
	rpc := New(sessions, nil, monitoring.NewReceiver(audit, time.Second), audit.Local, time.Second)
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	pb.RegisterGatewayServiceServer(server, rpc)
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()
	conn, err := grpc.NewClient("passthrough:///bufconn", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	gateway, err := pb.NewGatewayServiceClient(conn).SyncStatus(metadata.AppendToOutgoingContext(ctx, "gateway-id", "g", "gateway-token", "test-token"))
	if err != nil {
		t.Fatal(err)
	}

	storageOK := model.State{Status: "OK", Timestamp: 1}
	if err := gateway.Send(&pb.GatewayStatusMessage{

		Body: &pb.GatewayStatusMessage_StatusReportReq{StatusReportReq: &pb.StatusReportReq{
			GatewayId: "g",
			Timestamp: 1,
			Status: wire.Runtime(model.Runtime{
				Storage: model.Storage{Config: storageOK, Collection: storageOK, Log: storageOK},
			}),
		}},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-audit.started:
	case <-ctx.Done():
		t.Fatal("status audit did not start")
	}

	historyStream, err := pb.NewGatewayServiceClient(conn).QueryHistory(metadata.AppendToOutgoingContext(ctx, "gateway-id", "g", "gateway-token", "test-token"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = historyStream.Header(); err != nil {
		t.Fatal(err)
	}
	history := make(chan error, 1)
	go func() {
		_, err := sessions.History(ctx, "g", records.Filter{Device: "d"})
		history <- err
	}()
	request, err := historyStream.Recv()
	if err != nil || request.GetHistoryReq().GetDeviceId() != "d" {
		t.Fatalf("expected history request while audit is pending: %v, %v", request, err)
	}
	if err := historyStream.Send(&pb.GatewayHistoryMessage{
		RequestId: request.RequestId,
		Body:      &pb.GatewayHistoryMessage_HistoryResp{HistoryResp: &pb.HistoryResp{}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-history; err != nil {
		t.Fatalf("history response waited for audit: %v", err)
	}
	if view.Status().Runtime == nil {
		t.Fatal("status projection waited for the audit")
	}
	close(audit.resume)

}
