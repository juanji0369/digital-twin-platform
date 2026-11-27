package storage

import (
	"testing"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
	"github.com/yuzhiyi520/digital-twin-platform/internal/testpostgres"
)

func TestTimescaleHistory(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, testpostgres.URL(t), 7, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	now := model.Now()
	v := 0.001
	p := model.Sample{DeviceID: "d", PropertyID: "p", Timestamp: now, Value: &v, TransformType: "float64"}
	if err = s.WriteSamples(ctx, "a", 1, []model.Sample{p}); err != nil {
		t.Fatal(err)
	}
	filter := records.Filter{Device: "d", From: now, To: now + 1, Size: 1}
	page, err := s.History(ctx, "a", filter)
	if err != nil || page.Total != 1 || *page.Data[0].Value != v {
		t.Fatal(page, err)
	}
	p.Value = nil
	p.Code = "TIMEOUT"
	if err = s.WriteSamples(ctx, "a", 2, []model.Sample{p}); err != nil {
		t.Fatal(err)
	}
	page, err = s.History(ctx, "a", filter)
	if err != nil || page.Total != 1 || page.Data[0].Code != "TIMEOUT" {
		t.Fatal(page, err)
	}
	page, err = s.History(ctx, "b", filter)
	if err != nil || page.Total != 0 {
		t.Fatal(page, err)
	}
	snapshot := records.SnapshotRecord("a", model.Snapshot{Timestamp: now, Version: 2, Status: model.Runtime{CollectionDatabase: "OK"}})
	for i := 0; i < 2; i++ {
		if err = s.WriteSnapshot(ctx, snapshot); err != nil {
			t.Fatal(err)
		}
	}
	snapshot.Status.DeviceTotal++
	if err = s.WriteSnapshot(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	filter.Page = 2
	states, err := s.StatusHistory(ctx, "a", filter)
	if err != nil || states.Total != 2 || states.Data[0].Status.DeviceTotal != 1 {
		t.Fatal(states, err)
	}
}
