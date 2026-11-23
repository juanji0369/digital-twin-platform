package collection

import (
	"log/slog"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

// Batch 是一个上报周期内各采集项的最新结果。
type Batch struct {
	Timestamp, Version uint64
	Samples            map[model.Key]model.Sample
}

// Buffer 由网关运行状态锁保护，切换版本、切换流和取走批次共用同一边界。
type Buffer struct {
	latest   map[model.Key]model.Sample
	capacity int
}

func NewBuffer(capacity int) Buffer {
	return Buffer{latest: make(map[model.Key]model.Sample), capacity: capacity}
}

func (b *Buffer) Add(version uint64, batch []drivers.Result) {
	for _, r := range batch {
		if r.Version != version {
			continue
		}
		key := r.Sample.Key()
		if old, exists := b.latest[key]; exists {
			if old.Timestamp > r.Sample.Timestamp {
				continue
			}
		} else if len(b.latest) >= b.capacity {
			slog.Warn("周期上报缓存已满", "device", key.Device, "property", key.Property)
			continue
		}
		b.latest[key] = r.Sample
	}
}

func (b *Buffer) Take() map[model.Key]model.Sample {
	samples := b.latest
	b.latest = make(map[model.Key]model.Sample)
	return samples
}

func (b *Buffer) Clear() { clear(b.latest) }
