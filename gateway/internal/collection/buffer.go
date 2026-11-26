package collection

import (
	"log/slog"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

// Batch 是一个上报周期内各采集项的最新结果。
type Batch struct {
	Timestamp, Version uint64
	Samples            map[string]map[string]model.Sample
}

// Buffer 由网关运行状态锁保护，切换版本、切换流和取走批次共用同一边界。
type Buffer struct {
	latest          map[string]map[string]model.Sample
	count, capacity int
}

func NewBuffer(capacity int) Buffer {
	return Buffer{latest: make(map[string]map[string]model.Sample), capacity: capacity}
}

func (b *Buffer) Add(version uint64, batch []drivers.Result) {
	for _, r := range batch {
		// 旧版本轮询即使较迟返回，也不能更新当前版本的实时采样。
		if r.Version != version {
			continue
		}
		key := r.Sample.Key()
		points := b.latest[key.Device]
		if old, exists := points[key.Property]; exists {
			// 同一采集项按采样时间保留最新结果，防止乱序到达覆盖较新的值。
			if old.Timestamp > r.Sample.Timestamp {
				continue
			}
		} else if b.count >= b.capacity {
			// 缓存满时仍可更新已有采集项，其余采集项的这次实时结果会丢弃。
			slog.Warn("周期上报缓存已满", "device", key.Device, "property", key.Property)
			continue
		}
		if points == nil {
			points = make(map[string]model.Sample)
			b.latest[key.Device] = points
		}
		if _, exists := points[key.Property]; !exists {
			b.count++
		}
		points[key.Property] = r.Sample
	}
}

func (b *Buffer) Take() map[string]map[string]model.Sample {
	samples := b.latest
	// 交出原映射后换一张空表，让后续采集与上报批次各自使用独立数据。
	b.latest = make(map[string]map[string]model.Sample)
	b.count = 0
	return samples
}

func (b *Buffer) Clear() { clear(b.latest); b.count = 0 }
