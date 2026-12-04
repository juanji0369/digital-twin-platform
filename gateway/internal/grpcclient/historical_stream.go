package grpcclient

import (
	"context"

	"github.com/juanji0369/digital-twin-platform/gateway/internal/spool"

	"google.golang.org/protobuf/proto"
)

func historical[T any, P interface {
	*T
	proto.Message
}](ctx context.Context, g *Client, open openStream[T], q spool.Queue) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	st, err := open(ctx)
	if err != nil {
		return err
	}
	if _, err = st.Header(); err != nil {
		return err
	}
	done := streamEnd(st)
	// 建流后先排空已有缓存，之后等待新条目或数据库恢复的通知。
	op := "replay.samples"
	if q == spool.Snapshots {
		op = "replay.snapshots"
	}
	var entries []spool.Entry
	for ctx.Err() == nil {
		entries, err = g.Cache.ReadBatch(ctx, q, entries[:0])
		if err != nil {
			if ctx.Err() == nil {
				g.Runtime.CacheResult(op, err)
			}
			return err
		}
		if len(entries) == 0 {
			if g.Cache.IsOpen() {
				g.Runtime.CacheResult(op, nil)
			}
			select {
			case err := <-done:
				return err
			case <-ctx.Done():
				return ctx.Err()
			case <-g.Cache.Wake(q):
				continue
			}
		}
		for _, entry := range entries {
			v := new(T)
			if err = proto.Unmarshal(entry.Data, P(v)); err != nil {
				return err
			}
			if err = sendWithin(ctx, g.Timeout, cancel, func() error { return st.Send(v) }); err != nil {
				return err
			}
			err = g.Cache.Remove(ctx, q, entry.ID)
			if ctx.Err() == nil {
				g.Runtime.CacheResult(op, err)
			}
			if err != nil {
				return err
			}
		}
		clear(entries)
	}
	return ctx.Err()
}
