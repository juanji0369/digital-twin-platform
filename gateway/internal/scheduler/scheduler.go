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

func (q queue) Len() int { return len(q) }

func (q queue) Less(i, j int) bool { return q[i].next.Before(q[j].next) }

func (q queue) Swap(i, j int) {
	// 堆调整位置时同步更新索引，以便之后按任务 ID 找到并移除该任务。
	q[i], q[j] = q[j], q[i]
	q[i].index = i
	q[j].index = j
}

func (q *queue) Push(item any) {
	entry := item.(*entry)
	entry.index = len(*q)
	*q = append(*q, entry)
}

func (q *queue) Pop() any {
	old := *q
	i := len(old) - 1
	t := old[i]
	// heap 包已经把要取出的任务移到了末尾。清空旧槽位并把任务标记为离堆。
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
	busy          map[string]chan struct{}
	limit, active int
	wg            sync.WaitGroup
	running       sync.WaitGroup
	paused        bool
}

func New(ctx context.Context, limit int) *Scheduler {
	ctx, cancel := context.WithCancel(ctx)
	s := &Scheduler{ctx: ctx, cancel: cancel, limit: limit, wake: make(chan struct{}, 1), tasks: map[string]*entry{}, busy: map[string]chan struct{}{}}
	// 一个后台协程决定任务何时派发，实际任务各自在单独的协程执行。
	s.wg.Go(s.loop)
	return s
}

func (s *Scheduler) signal() {
	// 容量为一的唤醒通道只提醒循环重新检查任务堆。已有提醒时直接返回。
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Scheduler) Schedule(t Task, delay time.Duration) {
	s.schedule(t, delay, false)
}

// SchedulePoll 注册或更新轮询。周期相同时沿用原到期时间，在途读取继续使用派发时的闭包。
func (s *Scheduler) SchedulePoll(t Task) {
	s.schedule(t, t.Interval, true)
}

func (s *Scheduler) schedule(t Task, delay time.Duration, keepPollDeadline bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil || s.paused {
		return
	}
	// 任务 ID 是注册键。再次注册同名任务会更新执行内容和下次到期时间。
	if current := s.tasks[t.ID]; current != nil {
		if keepPollDeadline && current.task.Interval == t.Interval {
			current.task.Run = t.Run
			return
		}
		current.task = t
		current.next = time.Now().Add(delay)
		// 已入堆的任务立即调整位置，在途周期任务完成后会按新参数重新入堆。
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

// ConnectionDone returns the current poll even after its task was unregistered.
func (s *Scheduler) ConnectionDone(id string) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy[id]
}

func (s *Scheduler) Remove(id string) <-chan struct{} { return s.remove(id, true) }

// FinishLastRun 注销后续轮询，已发出的读取仍可消费完整响应并释放连接。
func (s *Scheduler) FinishLastRun(id string) { s.remove(id, false) }

func (s *Scheduler) remove(id string, cancelRunning bool) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.tasks[id]
	if e == nil {
		return nil
	}
	// 先从注册表移除，再按堆索引删除尚未执行的任务。
	delete(s.tasks, id)
	e.removed = true
	if e.index >= 0 {
		heap.Remove(&s.q, e.index)
	}
	// 取消在途执行，并把完成通道交给需要等待退出的调用方。
	if cancelRunning && e.cancel != nil {
		e.cancel()
	}
	s.signal()
	return e.done
}

// Shutdown 停止派发，给在途任务留出完成时间，超时后取消并等待其退出。
func (s *Scheduler) Shutdown(ctx context.Context) {
	s.mu.Lock()
	// 先禁止派发新任务，保证下面等待期间只剩已经派发的任务。
	s.paused = true
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.running.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
	// 已完成或停机超时后取消调度器上下文，给尚未完成的任务发送取消信号，再等待所有协程退出。
	s.cancel()
	s.Wait()
}

func (s *Scheduler) Wait() { s.wg.Wait() }

func (s *Scheduler) loop() {
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		delay := s.dispatch()
		// 下次执行时间由队首决定，队列变化时可提前唤醒重新计算。
		timer.Reset(delay)
		select {
		case <-s.ctx.Done():
			return
		case <-s.wake:
			// 收到唤醒时停止当前定时器并尝试清掉已到期信号，下轮按新时间重新等待。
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
	// 任务堆的队首总是最早到期的任务。队首还没到期时，后面的任务也不用检查。
	for len(s.q) > 0 && s.ctx.Err() == nil {
		e := s.q[0]
		if e.next.After(now) {
			delay = e.next.Sub(now)
			break
		}
		heap.Pop(&s.q)
		t := e.task
		// 连接忙时让同批其他连接先执行。占用解除后由 finish 唤醒调度。
		if t.Connection != "" && (s.active >= s.limit || s.busy[t.Connection] != nil) {
			deferred = append(deferred, e)
			continue
		}
		// 用子上下文支持单独移除任务。done 通道关闭表示本次执行已经结束。
		ctx, cancel := context.WithCancel(s.ctx)
		e.cancel = cancel
		e.done = make(chan struct{})
		if t.Connection != "" {
			s.active++
			s.busy[t.Connection] = e.done
		}
		// 一次性任务派发后即移出任务表，后续状态变化可重新注册同名任务。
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
	// 把因连接忙而暂缓的任务放回堆，保持原到期时间等待下一次派发。
	for _, e := range deferred {
		heap.Push(&s.q, e)
	}
	return delay
}

func (s *Scheduler) finish(e *entry, conn string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// 执行结束后通知等待者，归还并发名额并解除对应连接的占用。
	close(e.done)
	e.done = nil
	e.cancel = nil
	if conn != "" {
		s.active--
		delete(s.busy, conn)
	}
	// 只将仍注册的周期任务放回堆，防止已移除的旧任务重新运行。
	if !e.removed && s.tasks[e.task.ID] == e && e.task.Interval > 0 && s.ctx.Err() == nil {
		now := time.Now()
		if !e.next.After(now) {
			// 按原节拍跳过已经错过的执行点，避免补跑积压的轮询。
			e.next = e.next.Add((now.Sub(e.next)/e.task.Interval + 1) * e.task.Interval)
		}
		heap.Push(&s.q, e)
	}
	s.signal()
}
