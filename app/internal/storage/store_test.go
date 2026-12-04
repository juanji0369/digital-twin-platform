package storage

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/juanji0369/digital-twin-platform/internal/model"
	"github.com/juanji0369/digital-twin-platform/internal/records"
	"github.com/juanji0369/digital-twin-platform/internal/testpostgres"
)

func TestTimescaleHistory(t *testing.T) {
	ctx := t.Context()
	dsn := testpostgres.URL(t)
	s, err := Open(ctx, dsn, 7, 100, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	now := model.Now()
	v := 0.001
	p := model.Sample{DeviceID: "d", PropertyID: "p", Timestamp: now, Value: &v, TransformType: "float64"}
	if err = s.WriteSamples(ctx, []SampleHistoryBatch{{GatewayID: "a", Version: 1, Samples: []model.Sample{p}}}); err != nil {
		t.Fatal(err)
	}
	filter := records.Filter{Device: "d", From: now, To: now + 1, Size: 1}
	page, err := s.History(ctx, "a", filter)
	if err != nil || page.Total != 1 || *page.Data[0].Value != v {
		t.Fatal(page, err)
	}
	failed := p
	failed.Value = nil
	failed.Code = "TIMEOUT"
	if err = s.WriteSamples(ctx, []SampleHistoryBatch{
		{GatewayID: "a", Version: 1, Samples: []model.Sample{p}},
		{GatewayID: "b", Version: 1, Samples: []model.Sample{p}},
		{GatewayID: "a", Version: 2, Samples: []model.Sample{failed}},
	}); err != nil {
		t.Fatal(err)
	}
	page, err = s.History(ctx, "a", filter)
	if err != nil || page.Total != 1 || page.Data[0].Code != "TIMEOUT" {
		t.Fatal(page, err)
	}
	page, err = s.History(ctx, "b", filter)
	if err != nil || page.Total != 1 || page.Data[0].Value == nil || *page.Data[0].Value != v {
		t.Fatal(page, err)
	}
	snapshot := records.SnapshotRecord("a", model.Snapshot{Timestamp: now, Version: 2, Status: model.Runtime{CollectionDatabase: "OK"}})
	if err = s.WriteSnapshots(ctx, []records.StatusRecord{snapshot}); err != nil {
		t.Fatal(err)
	}
	updated := snapshot
	updated.Status.DeviceTotal++
	if err = s.WriteSnapshots(ctx, []records.StatusRecord{snapshot, updated, updated}); err != nil {
		t.Fatal(err)
	}
	filter.Page = 2
	states, err := s.StatusHistory(ctx, "a", filter)
	if err != nil || states.Total != 2 || states.Data[0].Status.DeviceTotal != 1 {
		t.Fatal(states, err)
	}
	gateway := "a"
	details := json.RawMessage(`{"message":"引号 \" 与反斜线 \\"}`)
	if err = s.AppendEvents(ctx, []records.Event{
		{ID: "first", Type: "gRPC.StatusReportReq", GatewayID: &gateway, OccurredAt: now, ReceivedAt: now, Details: details},
		{ID: "second", Type: "gRPC.StatusReportReq", OccurredAt: now, ReceivedAt: now, Details: details},
	}); err != nil {
		t.Fatal(err)
	}
	events, err := s.Events(ctx, records.Filter{From: now, To: now + 1, Size: 2, Type: "gRPC.StatusReportReq"})
	if err != nil || events.Total != 2 || len(events.Data) != 2 ||
		events.Data[0].GatewayID == nil || *events.Data[0].GatewayID != gateway || events.Data[1].GatewayID != nil ||
		!model.JSONEqual(events.Data[0].Details, details) {
		t.Fatal(events, err)
	}
}

func TestDatabaseConnectionTimesOutWhenPeerStopsResponding(t *testing.T) {
	c, peer := net.Pipe()
	t.Cleanup(func() { _ = c.Close(); _ = peer.Close() })
	conn := &databaseConn{Conn: c, timeout: 20 * time.Millisecond}
	if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("无响应的读取应超时，返回 %v", err)
	}
	if _, err := conn.Write([]byte{0}); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("无响应的写入应超时，返回 %v", err)
	}
}

func TestDatabaseTimeoutCoversEntireHandshake(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var size uint32
		if binary.Read(conn, binary.BigEndian, &size) != nil || size < 4 {
			return
		}
		if _, err = io.CopyN(io.Discard, conn, int64(size)-4); err != nil {
			return
		}
		// 模拟仍在逐字节响应的数据库。每次网络读取均未超时，整段认证仍应到期。
		frame := append([]byte{'S', 0, 0, 0, 100}, make([]byte, 96)...)
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for _, b := range frame {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			if _, err = conn.Write([]byte{b}); err != nil {
				return
			}
		}
	}()
	db, err := openDatabase("postgres://postgres@"+listener.Addr().String()+"/test?sslmode=disable", 120*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	start := time.Now()
	err = db.PingContext(t.Context())
	if !errors.Is(err, os.ErrDeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatalf("认证握手未按建连时限退出，耗时 %v，错误 %v", time.Since(start), err)
	}
}
