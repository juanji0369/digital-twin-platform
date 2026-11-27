package application

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/connectivity"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type publishRepo struct {
	domain.Repository
	view domain.View
}

func (r publishRepo) Publish(context.Context, string) (domain.View, bool, bool, error) {
	return r.view, true, true, nil
}

func TestPublishAppliesCommittedConfigurationWithoutAnotherRead(t *testing.T) {
	events := &domain.ConfigurationEvents{}
	sessions := connectivity.New(time.Second, nil, nil)
	sessions.SubscribeConfiguration(events)
	sessions.Register("g", domain.View{}, sha256.Sum256([]byte("token")))
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	stream, err := sessions.OpenStream(ctx, "g", "token", connectivity.Versions)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.CloseStream(stream)
	repo := publishRepo{view: domain.View{Version: 1, Config: model.Configuration{
		GatewayID: "g", Devices: []model.Device{{ID: "d"}},
	}}}
	s := New(repo, events, func(string, string, any) {})
	defer s.Close()
	if version, err := s.Publish(ctx, "g"); err != nil || version != 1 {
		t.Fatalf("发布返回版本 %d，错误 %v", version, err)
	}
	if versions, err := stream.NextVersions(); err != nil || !slices.Equal(versions, []uint64{1}) {
		t.Fatalf("网关收到版本 %v，错误 %v", versions, err)
	}
	if got := sessions.View("g").Status().Devices; got != 1 {
		t.Fatalf("网关收到版本通知后，App 的运行视图设备数应为 1，实际 %d", got)
	}
}

func TestCanceledWriteDoesNotBlockNextRequest(t *testing.T) {
	s := New(nil, nil, func(string, string, any) {})
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	returned := make(chan error, 1)
	go func() {
		_, err := submit(ctx, s, "g", "first", func() (int, error) { close(started); <-release; return 1, nil })
		returned <- err
	}()
	<-started
	cancel()
	if err := <-returned; !errors.Is(err, context.Canceled) {
		t.Errorf("expected cancellation, got %v", err)
	}
	_, err := submit(ctx, s, "g", "canceled", func() (int, error) { t.Error("canceled request was executed"); return 0, nil })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("unexpected queued request result: %v", err)
	}
	close(release)
	got, err := submit(t.Context(), s, "g", "next", func() (int, error) { return 2, nil })
	if got != 2 || err != nil {
		t.Fatalf("next request: %d, %v", got, err)
	}
}
