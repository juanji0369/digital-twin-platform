package status_test

import (
	"testing"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/status"
)

func TestStorageRecoveryKeepsOtherFaults(t *testing.T) {
	tracker := status.NewTracker()
	tracker.SetStorage(false, "history.write", "COLLECTION_DB_DISK_FULL")
	tracker.SetStorage(false, "archive", "COLLECTION_DB_READ_ONLY")
	tracker.SetStorage(false, "archive", "")
	if got := tracker.Snapshot(1).Status.Storage.Collection.Status; got != "COLLECTION_DB_DISK_FULL" || tracker.HistoryReady() {
		t.Fatalf("历史写入故障应保留，得到 %s", got)
	}
	tracker.SetStorage(false, "history.write", "")
	if !tracker.HistoryReady() {
		t.Fatal("最后一项故障恢复后应接收历史记录")
	}

	tracker.SetLog(true, "FILE_READ_ERROR")
	tracker.SetLog(false, "FILE_WRITE_ERROR")
	tracker.SetLog(false, "OK")
	if got := tracker.Snapshot(1).Status.Storage.Log.Status; got != "FILE_READ_ERROR" {
		t.Fatalf("日志读故障应保留，得到 %s", got)
	}
	tracker.SetLog(true, "OK")
	if got := tracker.Snapshot(1).Status.Storage.Log.Status; got != "OK" {
		t.Fatalf("日志读写均恢复，得到 %s", got)
	}
}
