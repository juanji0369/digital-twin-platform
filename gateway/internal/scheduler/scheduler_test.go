package scheduler

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestSchedulePollUsesCurrentDeadlineAndInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(t.Context(), 1)
		defer s.Shutdown(t.Context())
		runs := make(chan string, 4)
		task := Task{ID: "read", Connection: "device", Interval: 10 * time.Second, Run: func(context.Context) { runs <- "old" }}
		s.SchedulePoll(task)
		time.Sleep(4 * time.Second)
		task.Run = func(context.Context) { runs <- "new" }
		s.SchedulePoll(task)
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if len(runs) != 1 || <-runs != "new" {
			t.Fatal("同周期更新应保留到期时间并使用新闭包")
		}
		time.Sleep(time.Second)
		task.Interval = 5 * time.Second
		s.SchedulePoll(task)
		time.Sleep(4 * time.Second)
		synctest.Wait()
		if len(runs) != 0 {
			t.Fatal("周期变更后提前执行")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if len(runs) != 1 {
			t.Fatalf("新周期到期后执行次数 = %d", len(runs))
		}
		s.Remove(task.ID)
		s.SchedulePoll(task)
		time.Sleep(task.Interval)
		synctest.Wait()
		if len(runs) != 2 {
			t.Fatal("任务已移除，更新应重新注册")
		}
	})
}

func TestSchedulePollWhileShuttingDown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(t.Context(), 1)
		release := make(chan struct{})
		task := Task{ID: "read", Interval: time.Second, Run: func(context.Context) { <-release }}
		s.SchedulePoll(task)
		time.Sleep(task.Interval)
		synctest.Wait()
		stopped := make(chan struct{})
		go func() { s.Shutdown(t.Context()); close(stopped) }()
		synctest.Wait()
		// 在途读取尚未释放，调度器已暂停，但上下文仍有效。
		task.Interval = time.Hour
		s.SchedulePoll(task)
		s.SchedulePoll(Task{ID: "new", Interval: time.Second})
		s.mu.Lock()
		interval := s.tasks["read"].task.Interval
		_, registered := s.tasks["new"]
		s.mu.Unlock()
		close(release)
		<-stopped
		if interval != time.Second || registered {
			t.Fatal("停机期间修改或注册了轮询任务")
		}
	})
}

func TestConnectionDoneAfterPollRemoval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		s := New(ctx, 1)
		defer func() { cancel(); s.Wait() }()
		release := make(chan struct{})
		s.SchedulePoll(Task{ID: "poll", Connection: "c", Interval: time.Second, Run: func(context.Context) { <-release }})
		time.Sleep(time.Second)
		synctest.Wait()
		s.FinishLastRun("poll")
		done := s.ConnectionDone("c")
		if done == nil {
			t.Fatal("lost in-flight poll after removing its task")
		}
		select {
		case <-done:
			t.Fatal("poll still running")
		default:
		}
		close(release)
		<-done
		if s.ConnectionDone("c") != nil {
			t.Fatal("finished poll remains active")
		}
	})
}
