package audit

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

type blockedEventStore struct {
	Store
	writes chan int
}

func (s *blockedEventStore) AppendEvents(ctx context.Context, events []records.Event) error {
	s.writes <- len(events)
	<-ctx.Done()
	return ctx.Err()
}

func TestAuditMergesPendingEventsAndStopsAtShutdownDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &blockedEventStore{writes: make(chan int, 4)}
		s := New(store, time.Second)
		defer s.Close()
		s.Publish("first", "", nil)
		if n := <-store.writes; n != 1 {
			t.Fatalf("首批写入 %d 条", n)
		}
		for range 1100 {
			s.Publish("pending", "", nil)
		}
		time.Sleep(500 * time.Millisecond)
		start := time.Now()
		s.Close()
		if elapsed := time.Since(start); elapsed != time.Second {
			t.Fatalf("停机应在共用时限后结束，耗时 %v", elapsed)
		}
		if n := <-store.writes; n != 1100 {
			t.Fatalf("待写事件应合并为一批 1100 条，收到 %d 条", n)
		}
	})
}
