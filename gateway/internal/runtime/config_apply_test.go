package runtime

import (
	"path/filepath"
	"testing"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/history"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/status"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

func TestLatePollAfterConfigurationChange(t *testing.T) {
	g := &Gateway{version: 2, samples: collection.NewBuffer(1),
		history: history.NewBuffer(4, 0), status: status.NewTracker()}
	g.status.SetStorage(false, "open", "")
	p := drivers.Point{Version: 1, Device: "d", Property: model.Property{ID: "p"}}
	old := p.Result(12, 1, "")
	p.Version = 2
	current := p.Result(11, 2, "")
	g.accept(t.Context(), []drivers.Result{current, old})
	if sample := g.samples.Take()[current.Sample.Key()]; sample.Value == nil || *sample.Value != 2 {
		t.Fatalf("late old-version result replaced the current sample: %+v", sample)
	}
	store, err := records.Open(filepath.Join(t.TempDir(), "history.duckdb"), map[records.Table]records.Policy{records.History: {}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	g.business.Store(store)
	g.writeBatch(t.Context())
	page, err := store.History(t.Context(), records.Filter{Device: "d", From: 11, To: 13, Size: 10})
	if err != nil || len(page.Data) != 2 || page.Data[0].Sample.Timestamp != 11 || page.Data[1].Sample.Timestamp != 12 {
		t.Fatalf("late poll history: %+v, %v", page, err)
	}
}
