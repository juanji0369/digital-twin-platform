package exceptions

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/gatewayview"
)

func TestLoggerDrainsStateChanges(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	logger := NewLogger()
	change := gatewayview.StateChange{Object: "connection", DeviceID: "d", ID: "c", Before: "ok", After: "TIMEOUT", Timestamp: 12}
	logger.Publish(gatewayview.StateDelta{GatewayID: "g", Issues: []gatewayview.StateChange{change}})
	logger.Close()

	var entry gatewayview.StateDelta
	if err := json.Unmarshal(output.Bytes(), &entry); err != nil {
		t.Fatal(err)
	}
	if entry.GatewayID != "g" || len(entry.Issues) != 1 || entry.Issues[0] != change {
		t.Fatal(entry)
	}
}

func TestLoggerDropsNewestWhenFull(t *testing.T) {
	l := Logger{queue: make(chan gatewayview.StateDelta, 1)}
	l.Publish(gatewayview.StateDelta{GatewayID: "first"})
	done := make(chan struct{})
	go func() {
		l.Publish(gatewayview.StateDelta{GatewayID: "second"})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		<-l.queue
		t.Fatal("发布新日志被已满队列阻塞")
	}
	if got := <-l.queue; got.GatewayID != "first" {
		t.Fatalf("队列中的原日志被替换: %+v", got)
	}
}
