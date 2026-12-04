package spool

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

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

func (s *Store) IsOpen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db != nil
}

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
