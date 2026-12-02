package infrastructure

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/testpostgres"
)

func TestPublishRollsBackWhenDraftDeletionFails(t *testing.T) {
	ctx := t.Context()
	repo, err := testRepo(t, testpostgres.URL(t))
	if err != nil {
		t.Fatal(err)
	}

	before, _, err := repo.Current(ctx, "g")
	if err != nil {
		t.Fatal(err)
	}
	draft := model.Configuration{Name: "新名称", GatewayID: "g", ReportInterval: 2300}
	if _, err := repo.SaveDraft(ctx, "g", draft); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.db.ExecContext(ctx, `CREATE FUNCTION fail_delete() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'draft deletion failed'; END; $$; CREATE TRIGGER fail_delete BEFORE DELETE ON gateway_drafts FOR EACH ROW EXECUTE FUNCTION fail_delete()`); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := repo.Publish(ctx, "g"); err == nil {
		t.Fatal("expected publish to fail")
	}
	after, _, err := repo.Current(ctx, "g")
	if err != nil || after.Version != before.Version || after.Config.Name != before.Config.Name || after.Config.ReportInterval != before.Config.ReportInterval {
		t.Fatalf("published configuration after rollback: %+v, %v", after, err)
	}
	saved, exists, err := repo.Draft(ctx, "g")
	if err != nil || !exists || saved.Config.Name != draft.Name || saved.Config.ReportInterval != draft.ReportInterval {
		t.Fatalf("saved draft after rollback: %+v, %t, %v", saved, exists, err)
	}
}

func TestDisplayScalePublishAndReopen(t *testing.T) {
	ctx := t.Context()
	path := testpostgres.URL(t)
	repo, err := testRepo(t, path)
	if err != nil {
		t.Fatal(err)
	}
	var config model.Configuration
	err = json.Unmarshal([]byte(`{"name":"G","gatewayId":"g","devices":[{"id":"d","communication":[{"protocol":"MQTT","config":{"broker":"tcp://broker.test:1883","clientId":"worker","timeout":1000},"subscriptions":[{"id":"p","config":{"topic":"a","payloadType":"json","valuePath":"$.value"}}]}]}]}`), &config)
	if err != nil {
		t.Fatal(err)
	}
	publish := func() (domain.View, error) {
		t.Helper()
		if _, err := repo.SaveDraft(ctx, "g", config); err != nil {
			t.Fatal(err)
		}
		v, _, _, err := repo.Publish(ctx, "g")
		return v, err
	}
	original, err := publish()
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.db.Close(); err != nil {
		t.Fatal(err)
	}
	repo, err = New(testpostgres.DB(t, path))
	if err != nil {
		t.Fatal(err)
	}

	view, _, err := repo.Current(ctx, "g")
	if err != nil || view.Config.Devices[0].Communication[0].Subscriptions[0].Scale() != 1 {
		t.Fatalf("reopen: %v, %v", view, err)
	}
	point := &config.Devices[0].Communication[0].Subscriptions[0]
	for _, scale := range []float64{0, 0.001, math.MaxFloat64} {
		point.DisplayScale = &scale
		v, err := publish()
		if err != nil || v.Version != original.Version || *v.Config.Devices[0].Communication[0].Subscriptions[0].DisplayScale != scale || len(v.Changes) != 1 || !strings.HasSuffix(v.Changes[0], ".displayScale") {
			t.Fatalf("scale %g: %+v, %v", scale, v, err)
		}
	}
	scale := -1.0
	point.DisplayScale = &scale
	if _, err := publish(); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("invalid scale %g: %v", scale, err)
	}
}

func testRepo(t *testing.T, dsn string) (*Repository, error) {
	r, err := New(testpostgres.DB(t, dsn))
	if err == nil {
		_, err = r.Register(t.Context(), domain.Registration{ID: "g", Name: "g"})
	}
	return r, err
}
