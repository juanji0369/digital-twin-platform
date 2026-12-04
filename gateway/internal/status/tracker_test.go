package status_test

import (
	"testing"

	"github.com/juanji0369/digital-twin-platform/gateway/internal/status"
)

func TestStorageRecoveryKeepsOtherFaults(t *testing.T) {
	tracker := status.NewTracker()
	tracker.SetCache("history.write", "COLLECTION_DB_DISK_FULL")
	tracker.SetCache("archive", "COLLECTION_DB_READ_ONLY")
	tracker.SetCache("archive", "")
	if got := tracker.Snapshot(1).Status.CollectionDatabase; got != "COLLECTION_DB_DISK_FULL" {
		t.Fatalf("历史写入故障应保留，得到 %s", got)
	}
	tracker.SetCache("history.write", "")
	if tracker.Snapshot(1).Status.CollectionDatabase != "OK" {
		t.Fatal("最后一项故障恢复后应接收历史记录")
	}

}
