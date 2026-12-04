package spool

import (
	"context"
	"errors"
	"os"
)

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
