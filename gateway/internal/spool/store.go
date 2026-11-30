package spool

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/mattn/go-sqlite3"
	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/internal/batch"
	"google.golang.org/protobuf/proto"
)

type Queue int

const (
	Samples Queue = iota
	Snapshots
)

var queues = [...]struct{ table, column string }{{"pending_samples", "report"}, {"pending_status_snapshots", "snapshot"}}

const diskBudget int64 = 1 << 30

var ErrNotOpen = errors.New("补传缓存尚未打开")

var ErrCapacity = errors.New("补传缓存额度不足")

type Store struct {
	life     context.Context
	budget   int64
	pageSize int64
	mu       sync.Mutex
	db       *sql.DB
	path     string
	wake     [2]chan struct{}

	writeMu                            sync.Mutex
	ready                              *sync.Cond
	pending                            [2]batch.Buffer[proto.Message]
	accepting                          bool
	draining                           bool
	unwrittenBatches, unwrittenSamples int
	drainErr                           error
	cancelWrite                        context.CancelFunc
	done                               chan struct{}
	onWrite                            func(Queue, int, error)
}

func New(life context.Context, dir string, onWrite func(Queue, int, error)) *Store {
	s := &Store{life: life, onWrite: onWrite, budget: diskBudget, path: filepath.Join(dir, "gateway.sqlite"), wake: [2]chan struct{}{make(chan struct{}, 1), make(chan struct{}, 1)}}
	s.ready = sync.NewCond(&s.writeMu)
	return s
}
func (s *Store) signal(q Queue) {
	select {
	case s.wake[q] <- struct{}{}:
	default:
	}
}
func (s *Store) Wake(q Queue) <-chan struct{} { return s.wake[q] }
func (s *Store) IsOpen() bool                 { s.mu.Lock(); defer s.mu.Unlock(); return s.db != nil }
func (s *Store) Open() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.life.Err(); err != nil {
		return err
	}
	if s.db != nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	db, err := openSQLite(s.path)
	if err != nil {
		return err
	}
	if err = db.QueryRowContext(s.life, "PRAGMA page_size").Scan(&s.pageSize); err != nil {
		db.Close()
		return err
	}
	for _, q := range queues {
		if _, err = db.ExecContext(s.life, "CREATE TABLE IF NOT EXISTS "+q.table+"(queue_id INTEGER PRIMARY KEY AUTOINCREMENT,"+q.column+" BLOB NOT NULL)"); err != nil {
			db.Close()
			return err
		}
	}
	s.db = db
	s.writeMu.Lock()
	s.accepting = true
	if s.done != nil {
		// 上一次打开的写协程已退出，这次重开从新的写入周期开始计数。
		s.draining = false
		s.unwrittenBatches, s.unwrittenSamples = 0, 0
		s.drainErr = nil
	}
	s.done = make(chan struct{})
	writeCtx, cancel := context.WithCancel(s.life)
	s.cancelWrite = cancel
	go s.writePending(writeCtx)
	s.writeMu.Unlock()
	s.signal(Samples)
	s.signal(Snapshots)
	return nil
}

// BeginDrain 停止历史流领取新条目，停机期间提交的尾批留到下次接入。
func (s *Store) BeginDrain() {
	s.writeMu.Lock()
	s.draining = true
	s.writeMu.Unlock()
}

func (s *Store) Close(ctx context.Context) error {
	s.writeMu.Lock()
	s.accepting = false
	done, cancel := s.done, s.cancelWrite
	s.ready.Signal()
	s.writeMu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			cancel()
			return s.DrainError(ctx.Err())
		}
	}
	return s.DrainError(nil)
}

// 只读取写队列的记账，不等待 SQLite 锁或磁盘同步。
func (s *Store) DrainError(cause error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.drainErr == nil && s.unwrittenBatches == 0 {
		return cause
	}
	if err := errors.Join(s.drainErr, cause); err != nil {
		return fmt.Errorf("补传缓存排空失败，未交付 %d 批、%d 个样点: %w", s.unwrittenBatches, s.unwrittenSamples, err)
	}
	return nil
}

func sampleCounts(m proto.Message) (int, int) {
	r, ok := m.(*pb.CollectionReportReq)
	if !ok {
		return 0, 0
	}
	points := 0
	for _, d := range r.Devices {
		points += len(d.GetSamples())
	}
	return 1, points
}

// 预留溢出页、B 树更新、WAL 帧和删除队首所需的空间。空间紧张时先回收 WAL，再判断是否接收新批次。
func (s *Store) fits(ctx context.Context, pages int64) (bool, error) {
	page := s.pageSize
	var free int64
	if err := s.db.QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&free); err != nil {
		return false, err
	}
	used, err := s.occupied(ctx, page)
	if err != nil {
		return false, err
	}
	walBytes := pages*(page+24) + 4096
	reserve := s.deleteReserve()
	return used+max(0, pages-free)*page+walBytes+reserve <= s.budget, nil
}

// 为队首删除预留一次最大消息（32 MiB）和 SQLite 页开销，后到的小批次也不能占用这部分额度。
func (s *Store) deleteReserve() int64 { return min(40<<20, s.budget/3) }
func (s *Store) occupied(ctx context.Context, page int64) (int64, error) {
	// 未 checkpoint 的新页尚未反映在主文件长度中，以逻辑页数预留其落盘空间。
	var count int64
	if err := s.db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&count); err != nil {
		return 0, err
	}
	main, err := os.Stat(s.path)
	if err != nil {
		return 0, err
	}
	used := max(main.Size(), count*page)
	wal, err := os.Stat(s.path + "-wal")
	if err == nil {
		used += wal.Size()
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	return used, nil
}

// Enqueue 接管消息；发送方此后不再修改它。入队只持有切片锁。
func (s *Store) Enqueue(kind Queue, m proto.Message) {
	batches, points := sampleCounts(m)
	s.writeMu.Lock()
	if !s.accepting {
		if s.draining {
			s.drainErr = ErrNotOpen
			s.unwrittenBatches += batches
			s.unwrittenSamples += points
		}
		s.writeMu.Unlock()
		s.onWrite(kind, 1, ErrNotOpen)
		return
	}
	s.unwrittenBatches += batches
	s.unwrittenSamples += points
	s.pending[kind].Append(m)
	s.ready.Signal()
	s.writeMu.Unlock()
}

func (s *Store) writePending(ctx context.Context) {
	// 停机可能在其他阶段就耗尽时限，空闲的写协程也要能收到取消信号。
	stopWake := context.AfterFunc(ctx, func() {
		s.writeMu.Lock()
		s.ready.Signal()
		s.writeMu.Unlock()
	})
	s.writeMu.Lock()
	defer func() {
		s.accepting = false
		for i := range s.pending {
			s.pending[i].DiscardPending()
		}
		s.writeMu.Unlock()
		stopWake()
		s.cancelWrite()
		// 写协程负责关闭数据库。即使 SQLite 正在同步磁盘，调用方也只等到停机时限。
		s.mu.Lock()
		defer s.mu.Unlock()
		s.db.Close()
		s.db = nil
		close(s.done)
	}()
	for {
		for len(s.pending[Samples].Pending()) == 0 && len(s.pending[Snapshots].Pending()) == 0 {
			if !s.accepting || ctx.Err() != nil {
				return
			}
			s.ready.Wait()
		}
		// 每一轮两类各写一批，持续到达的采集数据也要让快照先完成这一轮。
		for _, kind := range [...]Queue{Samples, Snapshots} {
			if ctx.Err() != nil {
				return
			}
			buffer := &s.pending[kind]
			if len(buffer.Pending()) == 0 {
				continue
			}
			items := buffer.Swap()
			s.writeMu.Unlock()
			err := s.writeBatch(ctx, kind, items)
			batches, points := 0, 0
			for _, item := range items {
				b, p := sampleCounts(item)
				batches += b
				points += p
			}
			buffer.Release()
			s.writeMu.Lock()
			if err != nil && s.draining {
				s.drainErr = err
			} else {
				s.unwrittenBatches -= batches
				s.unwrittenSamples -= points
			}
			s.writeMu.Unlock()
			s.onWrite(kind, len(items), err)
			s.writeMu.Lock()
		}
	}
}

func (s *Store) writeBatch(ctx context.Context, kind Queue, items []proto.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// 小记录共享叶子页，按半页填充估算分裂开销；大记录另计溢出页。
	page := s.pageSize
	pages := int64(8)
	var leafBytes int64
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		size := int64(proto.Size(item)) + 32
		if size <= page-64 {
			leafBytes += size
		} else {
			pages += 1 + (size+page-5)/(page-4)
		}
	}
	pages += (2*leafBytes + page - 65) / (page - 64)
	fits, err := s.fits(ctx, pages)
	if err != nil {
		return err
	}
	if !fits {
		if _, err = s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			return err
		}
		if fits, err = s.fits(ctx, pages); err != nil {
			return err
		}
		if !fits {
			return ErrCapacity
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := queues[kind]
	insert, err := tx.PrepareContext(ctx, "INSERT INTO "+q.table+"("+q.column+") VALUES(?)")
	if err != nil {
		return err
	}
	defer insert.Close()
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw, err := proto.Marshal(item)
		if err != nil {
			return err
		}
		if _, err = insert.ExecContext(ctx, raw); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err == nil {
		s.signal(kind)
	}
	return err
}

type Entry struct {
	ID   int64
	Data []byte
}

// ReadBatch 复用调用方的发送切片；关闭读游标后才开始网络发送。
// 条数和字节数同时限制预读，单条较大的合法消息也能独立补传。
func (s *Store) ReadBatch(ctx context.Context, kind Queue, dst []Entry) ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writeMu.Lock()
	draining := s.draining
	s.writeMu.Unlock()
	if s.db == nil || draining {
		return dst, nil
	}
	q := queues[kind]
	rows, err := s.db.QueryContext(ctx, "SELECT queue_id,"+q.column+" FROM "+q.table+" ORDER BY queue_id LIMIT 64")
	if err != nil {
		return dst, err
	}
	defer rows.Close()
	for size := 0; size < 4<<20 && rows.Next(); {
		var row Entry
		if err = rows.Scan(&row.ID, &row.Data); err != nil {
			return dst, err
		}
		dst = append(dst, row)
		size += len(row.Data)
	}
	return dst, rows.Err()
}
func (s *Store) Remove(ctx context.Context, q Queue, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return ErrNotOpen
	}
	used, err := s.occupied(ctx, s.pageSize)
	if err != nil {
		return err
	}
	if used+s.deleteReserve() > s.budget {
		var busy, total, flushed int
		if err = s.db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &total, &flushed); err != nil {
			return err
		}
		if busy != 0 {
			return sqlite3.Error{Code: sqlite3.ErrBusy}
		}
	}
	_, err = s.db.ExecContext(ctx, "DELETE FROM "+queues[q].table+" WHERE queue_id=?", id)
	return err
}

func ErrorCode(err error, fallback string) string {
	if err == nil {
		return ""
	}
	var e sqlite3.Error
	if errors.As(err, &e) {
		switch e.Code {
		case sqlite3.ErrFull:
			return "COLLECTION_DB_DISK_FULL"
		case sqlite3.ErrReadonly:
			return "COLLECTION_DB_READ_ONLY"
		case sqlite3.ErrBusy, sqlite3.ErrLocked:
			return "COLLECTION_DB_LOCKED"
		case sqlite3.ErrCorrupt:
			return "COLLECTION_DB_CORRUPTED"
		case sqlite3.ErrNotADB, sqlite3.ErrFormat:
			return "COLLECTION_DB_INCOMPATIBLE"
		case sqlite3.ErrPerm, sqlite3.ErrAuth:
			return "COLLECTION_DB_PERMISSION_DENIED"
		}
	}
	switch {
	case errors.Is(err, syscall.ENOSPC):
		return "COLLECTION_DB_DISK_FULL"
	case errors.Is(err, syscall.EROFS):
		return "COLLECTION_DB_READ_ONLY"
	case errors.Is(err, os.ErrPermission):
		return "COLLECTION_DB_PERMISSION_DENIED"
	}
	return fallback
}
