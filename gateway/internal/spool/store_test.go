package spool

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestBudgetKeepsOldestAndReusesFreedPages(t *testing.T) {
	t.Chdir(t.TempDir())
	s := New("./data/gateway/business")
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
	if err := s.Add(Snapshots, first); err != nil {
		t.Fatal(err)
	}
	count := 0
	for ; count < 200; count++ {
		err := s.Add(Samples, second)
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
	_, b, err := s.Head(t.Context(), Snapshots)
	if err != nil || !bytes.Contains(b, first.Value) {
		t.Fatal("旧快照丢失", err)
	}
	for i := 0; i < count; i++ {
		id, _, err := s.Head(t.Context(), Samples)
		if err != nil || id != int64(i+1) {
			t.Fatal(id, err)
		}
		if err = s.Remove(t.Context(), Samples, id); err != nil {
			t.Fatal(err)
		}
		checkFiles()
	}
	if err = s.Add(Samples, second); err != nil {
		t.Fatal("释放空间后入队失败", err)
	}
	checkFiles()
}
