package scheduler

import (
	"container/heap"
	"context"
	"sync"
	"time"
)

type Task struct {
	ID         string
	Connection string
	Interval   time.Duration
	Run        func(context.Context)
}

type entry struct {
	task    Task
	next    time.Time
	index   int
	cancel  context.CancelFunc
	done    chan struct{}
	removed bool
}

type queue []*entry

func (q queue) Len() int           { return len(q) }
func (q queue) Less(i, j int) bool { return q[i].next.Before(q[j].next) }
func (q queue) Swap(i, j int)      { q[i], q[j] = q[j], q[i]; q[i].index = i; q[j].index = j }
func (q *queue) Push(item any)     { t := item.(*entry); t.index = len(*q); *q = append(*q, t) }
func (q *queue) Pop() any {
	old := *q
	i := len(old) - 1
	t := old[i]
	old[i] = nil
	*q = old[:i]
	t.index = -1
	return t
}

type Scheduler struct {
	ctx           context.Context
	cancel        context.CancelFunc
	mu            sync.Mutex
	wake          chan struct{}
	q             queue
	tasks         map[string]*entry
	busy          map[string]bool
	limit, active int
	wg            sync.WaitGroup
	running       sync.WaitGroup
	paused        bool
}

func New(ctx context.Context, limit int) *Scheduler {
	ctx, cancel := context.WithCancel(ctx)
	s := &Scheduler{ctx: ctx, cancel: cancel, limit: limit, wake: make(chan struct{}, 1), tasks: map[string]*entry{}, busy: map[string]bool{}}
	s.wg.Go(s.loop)
	return s
}

func (s *Scheduler) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Scheduler) Schedule(t Task, delay time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil || s.paused {
		return
	}
	if current := s.tasks[t.ID]; current != nil {
		current.task = t
		current.next = time.Now().Add(delay)
		if current.index >= 0 {
			heap.Fix(&s.q, current.index)
		}
	} else {
		e := &entry{task: t, next: time.Now().Add(delay)}
		s.tasks[t.ID] = e
		heap.Push(&s.q, e)
	}
	s.signal()
}

// UpdateRun 保留下次轮询时间；已经派发的读取继续使用启动时的版本。
func (s *Scheduler) UpdateRun(id string, run func(context.Context)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.tasks[id]; e != nil {
		e.task.Run = run
	}
}

func (s *Scheduler) Remove(id string) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.tasks[id]
	if e == nil {
		return nil
	}
	delete(s.tasks, id)
	e.removed = true
	if e.index >= 0 {
		heap.Remove(&s.q, e.index)
	}
	if e.cancel != nil {
		e.cancel()
	}
	s.signal()
	return e.done
}

// Shutdown 停止派发，给在途任务留出完成时间，超时后取消并等待其退出。
func (s *Scheduler) Shutdown(ctx context.Context) {
	s.mu.Lock()
	s.paused = true
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.running.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
	s.cancel()
	s.Wait()
}

func (s *Scheduler) Wait() { s.wg.Wait() }

func (s *Scheduler) loop() {
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		delay := s.dispatch()
		timer.Reset(delay)
		select {
		case <-s.ctx.Done():
			return
		case <-s.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
	}
}

func (s *Scheduler) dispatch() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	delay := time.Hour
	if s.paused {
		return delay
	}
	now := time.Now()
	var deferred []*entry
	for len(s.q) > 0 && s.ctx.Err() == nil {
		e := s.q[0]
		if e.next.After(now) {
			delay = e.next.Sub(now)
			break
		}
		heap.Pop(&s.q)
		t := e.task
		// 连接忙时让同批其他连接先执行。占用解除后由 finish 唤醒调度。
		if t.Connection != "" && (s.active >= s.limit || s.busy[t.Connection]) {
			deferred = append(deferred, e)
			continue
		}
		if t.Connection != "" {
			s.active++
			s.busy[t.Connection] = true
		}
		ctx, cancel := context.WithCancel(s.ctx)
		e.cancel = cancel
		e.done = make(chan struct{})
		if t.Interval == 0 {
			delete(s.tasks, t.ID)
		}
		s.running.Add(1)
		s.wg.Go(func() {
			defer s.running.Done()
			defer cancel()
			t.Run(ctx)
			s.finish(e, t.Connection)
		})
	}
	for _, e := range deferred {
		heap.Push(&s.q, e)
	}
	return delay
}

func (s *Scheduler) finish(e *entry, conn string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(e.done)
	e.done = nil
	e.cancel = nil
	if conn != "" {
		s.active--
		delete(s.busy, conn)
	}
	if !e.removed && s.tasks[e.task.ID] == e && e.task.Interval > 0 && s.ctx.Err() == nil {
		now := time.Now()
		if !e.next.After(now) {
			e.next = e.next.Add((now.Sub(e.next)/e.task.Interval + 1) * e.task.Interval)
		}
		heap.Push(&s.q, e)
	}
	s.signal()
}
