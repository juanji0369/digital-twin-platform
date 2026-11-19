package drivers

import (
	"context"
	"sync"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type Driver interface {
	Update([]Point)
	Poll(context.Context, Point) (float64, string)
	Close()
}

type Callbacks struct {
	State func(string)
	Batch func(context.Context, []Result)
}

type Constructor func(context.Context, model.ConnectionOptions, Callbacks) (Driver, error)

type pointSet struct {
	mu     sync.RWMutex
	points []Point
}

func (p *pointSet) load() []Point         { p.mu.RLock(); defer p.mu.RUnlock(); return p.points }
func (p *pointSet) Update(points []Point) { p.mu.Lock(); p.points = points; p.mu.Unlock() }

func ms(n uint32) time.Duration { return time.Duration(n) * time.Millisecond }
func wait(ctx context.Context, t time.Duration) bool {
	timer := time.NewTimer(t)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
