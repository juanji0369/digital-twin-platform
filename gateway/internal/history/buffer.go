package history

import (
	"context"
	"errors"
	"strings"
	"sync"
	"syscall"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

// Buffer 保存尚未提交的历史记录。调度器串行调用 Flush。
type Buffer struct {
	mu      sync.Mutex
	samples writeQueue[records.HistoryRecord]
	states  writeQueue[records.StatusRecord]
}

type writeQueue[T any] struct {
	pending []T
	batch   []T
}

// 轮换后新记录进入空队列，失败批次保留并优先重试。
func (q *writeQueue[T]) rotate() []T {
	if len(q.batch) == 0 && len(q.pending) > 0 {
		if q.batch == nil {
			q.batch = make([]T, 0, cap(q.pending))
		}
		q.batch, q.pending = q.pending, q.batch
	}
	return q.batch
}

func (q *writeQueue[T]) committed() {
	clear(q.batch)
	q.batch = q.batch[:0]
}

func NewBuffer(samples, states int) *Buffer {
	return &Buffer{
		samples: writeQueue[records.HistoryRecord]{pending: make([]records.HistoryRecord, 0, samples)},
		states:  writeQueue[records.StatusRecord]{pending: make([]records.StatusRecord, 0, states)},
	}
}

func (b *Buffer) AddSamples(batch []drivers.Result) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range batch {
		if len(b.samples.pending) == cap(b.samples.pending) {
			break
		}
		if r.Store {
			b.samples.pending = append(b.samples.pending, records.HistoryRecord{Sample: r.Sample, Precision: r.Precision})
		}
	}
}

func (b *Buffer) AddSnapshot(id string, s model.Snapshot) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.states.pending) == cap(b.states.pending) {
		return
	}
	record := records.SnapshotRecord(id, s)
	record.ID = model.ID()
	b.states.pending = append(b.states.pending, record)
}

func diskFull(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, syscall.ENOSPC) ||
		strings.Contains(strings.ToLower(err.Error()), "no space left on device")
}

func writeWithSpaceRecovery(ctx context.Context, store *records.Store, table records.Table, write func() error) error {
	err := write()
	if !diskFull(err) {
		return err
	}
	removed, cleanup := store.DiscardOldestDay(ctx, table)
	if cleanup != nil {
		return errors.Join(err, cleanup)
	}
	if !removed {
		return err
	}
	return write()
}

func ErrorCode(err error, fallback string) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	switch {
	case diskFull(err):
		return "COLLECTION_DB_DISK_FULL"
	case errors.Is(err, syscall.EROFS) || strings.Contains(msg, "read-only"):
		return "COLLECTION_DB_READ_ONLY"
	case errors.Is(err, syscall.EACCES) || strings.Contains(msg, "permission denied"):
		return "COLLECTION_DB_PERMISSION_DENIED"
	case strings.Contains(msg, "conflicting lock") || strings.Contains(msg, "could not set lock"):
		return "COLLECTION_DB_LOCKED"
	case strings.Contains(msg, "not a valid duckdb") || strings.Contains(msg, "corrupt"):
		return "COLLECTION_DB_CORRUPTED"
	case strings.Contains(msg, "incompatible") || strings.Contains(msg, "unsupported storage version"):
		return "COLLECTION_DB_INCOMPATIBLE"
	default:
		return fallback
	}
}

// Flush 返回本轮是否提交了记录，供停机时继续处理剩余队列。
func (b *Buffer) Flush(ctx context.Context, store *records.Store, result func(operation, code string, err error)) bool {
	if store == nil {
		return false
	}
	b.mu.Lock()
	history := b.samples.rotate()
	states := b.states.rotate()
	b.mu.Unlock()
	committed := false
	if len(history) > 0 {
		err := writeWithSpaceRecovery(ctx, store, records.History, func() error { return store.WriteHistory(ctx, history) })
		if err == nil {
			b.samples.committed()
			committed = true
		}
		result("history.write", ErrorCode(err, "COLLECTION_DB_WRITE_ERROR"), err)
	}
	if len(states) > 0 {
		err := writeWithSpaceRecovery(ctx, store, records.StatusHistory, func() error { return store.WriteStatus(ctx, states) })
		if err == nil {
			b.states.committed()
			committed = true
		}
		result("status.write", ErrorCode(err, "COLLECTION_DB_WRITE_ERROR"), err)
	}
	return committed
}
