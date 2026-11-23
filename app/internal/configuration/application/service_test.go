package application

import (
	"context"
	"errors"
	"testing"
)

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
