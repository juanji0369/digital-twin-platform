package status

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/juanji0369/digital-twin-platform/gateway/internal/scheduler"
	"github.com/juanji0369/digital-twin-platform/internal/model"
)

func TestSnapshotWindowsAndConfigCommit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		tasks := scheduler.New(ctx, 1)
		defer func() { cancel(); tasks.Wait() }()
		var sent []model.Snapshot
		m := NewManager(tasks, time.Second, func(_ context.Context, s model.Snapshot) { sent = append(sent, s) })
		m.Commit(1, 1, 1, 1)
		synctest.Wait()
		if len(sent) != 1 || sent[0].Version != 1 {
			t.Fatal(sent)
		}
		m.BeginApply()
		m.Connection(ctx, "c", "d", "TIMEOUT")
		m.ReportCurrent()
		synctest.Wait()
		if len(sent) != 2 || sent[1].Version != 1 || len(sent[1].Status.ConnectionIssues) != 0 {
			t.Fatal(sent)
		}
		m.Commit(2, 1, 1, 2)
		m.Connection(ctx, "c", "d", "CONNECTION_ERROR")
		synctest.Wait()
		if len(sent) != 2 {
			t.Fatal(sent)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if len(sent) != 3 || sent[2].Version != 2 || sent[2].Status.ConnectionIssues[0].Status != "CONNECTION_ERROR" {
			t.Fatal(sent)
		}
		m.Connection(ctx, "c", "d", "OK")
		m.BeginDrain()
		tasks.Shutdown(ctx)
		m.Finish(ctx)
		if len(sent) != 4 || len(sent[3].Status.ConnectionIssues) != 0 {
			t.Fatal(sent)
		}
	})
}
