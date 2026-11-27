package spool

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/mattn/go-sqlite3"
	"github.com/yuzhiyi520/digital-twin-platform/internal/sqlite"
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
	budget   int64
	pageSize int64
	mu       sync.Mutex
	db       *sql.DB
	path     string
	wake     [2]chan struct{}
}

func New(dir string) *Store {
	return &Store{budget: diskBudget, path: filepath.Join(dir, "gateway.sqlite"), wake: [2]chan struct{}{make(chan struct{}, 1), make(chan struct{}, 1)}}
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
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	db, err := sqlite.Open(s.path)
	if err != nil {
		return err
	}
	if err = db.QueryRow("PRAGMA page_size").Scan(&s.pageSize); err != nil {
		db.Close()
		return err
	}
	for _, q := range queues {
		if _, err = db.Exec("CREATE TABLE IF NOT EXISTS " + q.table + "(queue_id INTEGER PRIMARY KEY AUTOINCREMENT," + q.column + " BLOB NOT NULL)"); err != nil {
			db.Close()
			return err
		}
	}
	s.db = db
	s.signal(Samples)
	s.signal(Snapshots)
	return nil
}
func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		s.db.Close()
		s.db = nil
	}
}

// 预留溢出页、B 树更新、WAL 帧和删除队首所需的空间。空间紧张时先回收 WAL，再判断是否接收新批次。
func (s *Store) fits(n int) (bool, error) {
	page := s.pageSize
	var free int64
	if err := s.db.QueryRow("PRAGMA freelist_count").Scan(&free); err != nil {
		return false, err
	}
	pages := (int64(n)+page-5)/(page-4) + 8
	used, err := s.occupied(page)
	if err != nil {
		return false, err
	}
	walBytes := pages*(page+24) + 4096
	reserve := s.deleteReserve()
	return walBytes <= reserve && used+max(0, pages-free)*page+walBytes+reserve <= s.budget, nil
}

// 为队首删除预留一次最大消息（32 MiB）和 SQLite 页开销，后到的小批次也不能占用这部分额度。
func (s *Store) deleteReserve() int64 { return min(40<<20, s.budget/3) }
func (s *Store) occupied(page int64) (int64, error) {
	// 未 checkpoint 的新页尚未反映在主文件长度中，以逻辑页数预留其落盘空间。
	var count int64
	if err := s.db.QueryRow("PRAGMA page_count").Scan(&count); err != nil {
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
func (s *Store) Add(kind Queue, m proto.Message) error {
	data, err := proto.Marshal(m)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return ErrNotOpen
	}
	fits, err := s.fits(len(data))
	if err != nil {
		return err
	}
	if !fits {
		if _, err = s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			return err
		}
		if fits, err = s.fits(len(data)); err != nil {
			return err
		}
		if !fits {
			return ErrCapacity
		}
	}
	q := queues[kind]
	_, err = s.db.Exec("INSERT INTO "+q.table+"("+q.column+") VALUES(?)", data)
	if err == nil {
		s.signal(kind)
	}
	return err
}

// 查询仅复制队首数据，网络发送期间不持有 SQLite 读事务。
func (s *Store) Head(ctx context.Context, kind Queue) (int64, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return 0, nil, nil
	}
	var id int64
	var data []byte
	q := queues[kind]
	err := s.db.QueryRowContext(ctx, "SELECT queue_id,"+q.column+" FROM "+q.table+" ORDER BY queue_id LIMIT 1").Scan(&id, &data)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return id, data, err
}
func (s *Store) Remove(ctx context.Context, q Queue, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	used, err := s.occupied(s.pageSize)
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
