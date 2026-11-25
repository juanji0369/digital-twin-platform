package exceptions

import (
	"log/slog"
	"sync"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/gatewayview"
)

type Logger struct {
	mu    sync.RWMutex
	queue chan gatewayview.StateDelta
	done  chan struct{}
}

func NewLogger() *Logger {
	queue := make(chan gatewayview.StateDelta, 128)
	l := &Logger{queue: queue, done: make(chan struct{})}
	go func() {
		defer close(l.done)
		for d := range queue {
			slog.Info("网关状态增量", "gatewayId", d.GatewayID, "normal", d.Normal, "unknown", d.Unknown, "issues", d.Issues)
		}
	}()
	return l
}

func (l *Logger) Publish(d gatewayview.StateDelta) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	select {
	case l.queue <- d:
	default:
		// 队列已满或已关闭时丢弃新日志，状态处理继续执行。
	}
}

func (l *Logger) Close() {
	l.mu.Lock()
	if l.queue != nil {
		close(l.queue)
		l.queue = nil
	}
	l.mu.Unlock()
	// 等待后台协程记录完已接收的增量。
	<-l.done
}
