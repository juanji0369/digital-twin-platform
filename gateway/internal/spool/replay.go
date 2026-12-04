package spool

import (
	"context"

	"github.com/mattn/go-sqlite3"
)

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
