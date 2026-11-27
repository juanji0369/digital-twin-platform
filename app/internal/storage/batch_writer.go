package storage

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/internal/batch"
)

// BatchWriter 在接收切片和写入切片之间交换，数据库调用期间仍可追加新记录。
type BatchWriter[T any] struct {
	mu      sync.Mutex
	ready   *sync.Cond
	buffer  batch.Buffer[T]
	closing bool
	done    chan struct{}
	cancel  context.CancelFunc
	close   sync.Once
	timeout time.Duration
	kind    string
}

func NewBatchWriter[T any](kind string, timeout time.Duration, write func(context.Context, []T) error) *BatchWriter[T] {
	ctx, cancel := context.WithCancel(context.Background())
	w := &BatchWriter[T]{kind: kind, timeout: timeout, done: make(chan struct{}), cancel: cancel}
	w.ready = sync.NewCond(&w.mu)
	go w.run(ctx, write)
	return w
}

func (w *BatchWriter[T]) Append(record T) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closing {
		w.buffer.Append(record)
		w.ready.Signal()
	}
}

func (w *BatchWriter[T]) run(ctx context.Context, write func(context.Context, []T) error) {
	defer close(w.done)

	for {
		w.mu.Lock()
		for len(w.buffer.Pending()) == 0 && !w.closing {
			w.ready.Wait()
		}
		if ctx.Err() != nil || len(w.buffer.Pending()) == 0 {
			w.mu.Unlock()
			return
		}
		items := w.buffer.Swap()
		w.mu.Unlock()

		writeCtx, cancel := context.WithTimeout(ctx, w.timeout)
		err := write(writeCtx, items)
		cancel()
		if err != nil {
			slog.Error("批量写入失败", "type", w.kind, "count", len(items), "error", err)
		}
		w.buffer.Release()
	}
}

func (w *BatchWriter[T]) Close() {
	w.close.Do(func() {
		w.mu.Lock()
		w.closing = true
		w.ready.Signal()
		w.mu.Unlock()
		defer w.cancel()
		timer := time.NewTimer(w.timeout)
		defer timer.Stop()
		select {
		case <-w.done:
		case <-timer.C:
			w.cancel()
			w.mu.Lock()
			pending := len(w.buffer.Pending())
			w.buffer.DiscardPending()
			w.mu.Unlock()
			slog.Warn("停机批量写入排空超时", "type", w.kind, "pending", pending)
		}
	})
}
