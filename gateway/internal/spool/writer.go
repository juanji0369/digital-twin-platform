package spool

import (
	"context"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"

	"google.golang.org/protobuf/proto"
)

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
	pages, err := estimateBatchPages(ctx, items, s.pageSize)
	if err != nil {
		return err
	}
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

func estimateBatchPages(ctx context.Context, items []proto.Message, page int64) (int64, error) {
	// 小记录共享叶子页，按半页填充估算分裂开销；大记录另计溢出页。
	pages := int64(8)
	var leafBytes int64
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		size := int64(proto.Size(item)) + 32
		if size <= page-64 {
			leafBytes += size
		} else {
			pages += 1 + (size+page-5)/(page-4)
		}
	}
	pages += (2*leafBytes + page - 65) / (page - 64)
	return pages, nil
}
