package spool

import (
	"bytes"
	"errors"
	"os"
	"sync"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestBudgetKeepsOldestAndReusesFreedPages(t *testing.T) {
	t.Chdir(t.TempDir())
	committed := make(chan error, 1)
	s := New("./data/gateway/business", func(_ Queue, _ int, err error) { committed <- err })
	add := func(q Queue, m proto.Message) error { s.Enqueue(q, m); return <-committed }
	s.budget = 1 << 20
	if err := s.Open(); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	checkFiles := func() {
		t.Helper()
		var total int64
		for _, path := range []string{s.path, s.path + "-wal"} {
			if f, err := os.Stat(path); err == nil {
				total += f.Size()
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
		}
		if total > s.budget {
			t.Fatalf("数据库和 WAL 共 %d 字节，预算 %d", total, s.budget)
		}
	}
	first := wrapperspb.Bytes(bytes.Repeat([]byte("a"), 8192))
	second := wrapperspb.Bytes(bytes.Repeat([]byte("b"), 8192))
	if err := add(Snapshots, first); err != nil {
		t.Fatal(err)
	}
	count := 0
	for ; count < 200; count++ {
		err := add(Samples, second)
		if errors.Is(err, ErrCapacity) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		checkFiles()
	}
	if count == 0 || count == 200 {
		t.Fatal(count)
	}
	entries, err := s.ReadBatch(t.Context(), Snapshots, nil)
	if err != nil || len(entries) != 1 || !bytes.Contains(entries[0].Data, first.Value) {
		t.Fatal("旧快照丢失", err)
	}
	for i := 0; i < count; i++ {
		entries, err := s.ReadBatch(t.Context(), Samples, nil)
		if err != nil || len(entries) == 0 || entries[0].ID != int64(i+1) {
			t.Fatal(entries, err)
		}
		if err = s.Remove(t.Context(), Samples, entries[0].ID); err != nil {
			t.Fatal(err)
		}
		checkFiles()
	}
	if err = add(Samples, second); err != nil {
		t.Fatal("释放空间后入队失败", err)
	}
	checkFiles()
}

func TestPendingWritesAlternateAndCommitBeforeReplay(t *testing.T) {
	type outcome struct {
		kind  Queue
		count int
		err   error
	}
	writes := make(chan outcome, 4)
	resume := make(chan struct{})
	first := true
	s := New(t.TempDir(), func(q Queue, n int, err error) {
		writes <- outcome{q, n, err}
		if first {
			first = false
			<-resume
		}
	})
	if err := s.Open(); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	<-s.Wake(Samples)
	<-s.Wake(Snapshots)
	s.Enqueue(Samples, wrapperspb.String("first"))
	if got := <-writes; got != (outcome{Samples, 1, nil}) {
		t.Fatal(got)
	}
	<-s.Wake(Samples)
	for _, value := range []string{"second", "third"} {
		s.Enqueue(Samples, wrapperspb.String(value))
	}
	s.Enqueue(Snapshots, wrapperspb.String("snapshot"))
	select {
	case <-s.Wake(Samples):
		t.Fatal("事务提交前唤醒了补传")
	default:
	}
	release()
	if got := <-writes; got != (outcome{Snapshots, 1, nil}) {
		t.Fatal(got)
	}
	if got := <-writes; got != (outcome{Samples, 2, nil}) {
		t.Fatal(got)
	}
	<-s.Wake(Samples)
	<-s.Wake(Snapshots)
	rows, err := s.ReadBatch(t.Context(), Samples, nil)
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	for i, want := range []string{"first", "second", "third"} {
		var v wrapperspb.StringValue
		if err := proto.Unmarshal(rows[i].Data, &v); err != nil || v.Value != want {
			t.Fatal(i, v.Value, err)
		}
	}
	// 第二条记录编码失败，事务必须连同已插入的第一条一起回滚。
	err = s.writeBatch(Samples, []proto.Message{wrapperspb.String("fourth"), wrapperspb.String(string([]byte{0xff}))})
	if err == nil {
		t.Fatal("非法字符串应导致写入失败")
	}
	rows, err = s.ReadBatch(t.Context(), Samples, rows[:0])
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	select {
	case <-s.Wake(Samples):
		t.Fatal("回滚后唤醒了补传")
	default:
	}
}
