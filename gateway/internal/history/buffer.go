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
	// 旧批次仍有数据时保持原样，待处理的新记录继续留在 pending。
	if len(q.batch) == 0 && len(q.pending) > 0 {
		// 第一次轮换才分配另一块同容量的缓冲，后续直接交换切片。
		if q.batch == nil {
			q.batch = make([]T, 0, cap(q.pending))
		}
		// 交换的是切片本身，整批待写数据无需逐条复制。下次追加使用另一块缓冲。
		q.batch, q.pending = q.pending, q.batch
	}
	return q.batch
}

func (q *writeQueue[T]) committed() {
	// 提交后释放元素引用，保留底层容量给下一次轮换。
	clear(q.batch)
	q.batch = q.batch[:0]
}

func NewBuffer(samples, states int) *Buffer {
	// 采集历史和状态历史各有自己的轮换队列和容量。
	return &Buffer{
		samples: writeQueue[records.HistoryRecord]{pending: make([]records.HistoryRecord, 0, samples)},
		states:  writeQueue[records.StatusRecord]{pending: make([]records.StatusRecord, 0, states)},
	}
}

func (b *Buffer) AddSamples(batch []drivers.Result) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range batch {
		// 待写队列达到各自容量后丢弃后续新记录，已经排队的数据仍保留。
		if len(b.samples.pending) == cap(b.samples.pending) {
			break
		}
		// 使用采样时携带的存储开关和精度，后续配置变更不会改写这条记录。
		if r.Store {
			b.samples.pending = append(b.samples.pending, records.HistoryRecord{Sample: r.Sample, Precision: r.Precision})
		}
	}
}

func (b *Buffer) AddSnapshot(id string, s model.Snapshot) {
	b.mu.Lock()
	defer b.mu.Unlock()
	// 状态历史也只向待写队列追加。队列满时丢弃本次状态，已排队的记录照常提交。
	if len(b.states.pending) == cap(b.states.pending) {
		return
	}
	record := records.SnapshotRecord(id, s)
	// 为同毫秒内的多个状态变化分配独立标识。
	record.ID = model.ID()
	b.states.pending = append(b.states.pending, record)
}

func diskFull(err error) bool {
	if err == nil {
		return false
	}
	// DuckDB 可能仅在错误文本中暴露磁盘已满。
	return errors.Is(err, syscall.ENOSPC) ||
		strings.Contains(strings.ToLower(err.Error()), "no space left on device")
}

func writeWithSpaceRecovery(ctx context.Context, store *records.Store, table records.Table, write func() error) error {
	err := write()
	if !diskFull(err) {
		return err
	}
	// 只清理发生写入错误的表，成功释放最旧的一天后原批次重试一次。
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
	// 统一识别系统错误和驱动返回的错误文本，方便平台区分历史库故障。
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
	// 只在切换队列时持锁，数据库写入期间仍可向待写队列追加。
	b.mu.Lock()
	history := b.samples.rotate()
	states := b.states.rotate()
	b.mu.Unlock()
	// 两张表独立提交，一张表失败时保留其批次，另一张表仍可写入。
	committed := false
	if len(history) > 0 {
		err := writeWithSpaceRecovery(ctx, store, records.History, func() error { return store.WriteHistory(ctx, history) })
		if err == nil {
			b.samples.committed()
			committed = true
		}
		// 回调分别更新两类写入操作的状态，某一类成功只清除自己的故障。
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
