package drivers

import (
	"context"
	"sync"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type Driver interface {
	Close()
}

type ConnectionUpdater interface{ UpdateConnection(model.ConnectionOptions) }

type RequestPoller interface {
	PollRequest(context.Context, model.RequestOptions, []collection.Point)
}

type PointSubscriber interface {
	Update([]collection.Point)
}

type Callbacks struct {
	State func(string)
	Batch func(context.Context, []collection.Result)
}

type Constructor func(context.Context, model.ConnectionOptions, []collection.Point, Callbacks) (Driver, error)

type pointSet struct {
	mu     sync.RWMutex
	points []collection.Point
}

func (p *pointSet) load() []collection.Point {
	// 读锁只保护取切片的过程。更新会换掉整个切片，读者可以继续遍历自己拿到的旧切片。
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.points
}

func (p *pointSet) Update(points []collection.Point) {
	// 在写锁内替换整份采集项，使收包协程一次看到同一版本的采集项。
	p.mu.Lock()
	p.points = points
	p.mu.Unlock()
}

func ms(n uint32) time.Duration { return time.Duration(n) * time.Millisecond }

func wait(ctx context.Context, t time.Duration) bool {
	timer := time.NewTimer(t)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		// 连接关闭时立即结束等待，避免停机被重试间隔拖住。
		return false
	case <-timer.C:
		return true
	}
}
