package history

import (
	"context"
	"errors"
	"slices"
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
	samples []records.HistoryRecord
	states  []records.StatusRecord
}

func NewBuffer(samples, states int) *Buffer {
	return &Buffer{samples: make([]records.HistoryRecord, 0, samples), states: make([]records.StatusRecord, 0, states)}
}

func (b *Buffer) AddSamples(batch []drivers.Result) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range batch {
		if len(b.samples) == cap(b.samples) {
			break
		}
		if r.Store {
			b.samples = append(b.samples, records.HistoryRecord{Sample: r.Sample, Precision: r.Precision})
		}
	}
}

func (b *Buffer) AddSnapshot(id string, s model.Snapshot) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.states) == cap(b.states) {
		return
	}
	record := records.SnapshotRecord(id, s)
	record.ID = model.ID()
	b.states = append(b.states, record)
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

func (b *Buffer) Flush(ctx context.Context, store *records.Store, result func(operation, code string, err error)) {
	if store == nil {
		return
	}
	// 写入期间允许在队尾添加记录。提交成功后才释放对应的队首。
	b.mu.Lock()
	history := slices.Clone(b.samples)
	states := slices.Clone(b.states)
	b.mu.Unlock()
	if len(history) > 0 {
		err := writeWithSpaceRecovery(ctx, store, records.History, func() error { return store.WriteHistory(ctx, history) })
		if err == nil {
			b.mu.Lock()
			b.samples = slices.Delete(b.samples, 0, len(history))
			b.mu.Unlock()
		}
		result("history.write", ErrorCode(err, "COLLECTION_DB_WRITE_ERROR"), err)
	}
	if len(states) > 0 {
		err := writeWithSpaceRecovery(ctx, store, records.StatusHistory, func() error { return store.WriteStatus(ctx, states) })
		if err == nil {
			b.mu.Lock()
			b.states = slices.Delete(b.states, 0, len(states))
			b.mu.Unlock()
		}
		result("status.write", ErrorCode(err, "COLLECTION_DB_WRITE_ERROR"), err)
	}
}
