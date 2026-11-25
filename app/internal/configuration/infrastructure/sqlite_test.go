package infrastructure

import (
	"encoding/json"
	"errors"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

func TestPublishRollsBackWhenDraftDeletionFails(t *testing.T) {
	ctx := t.Context()
	repo, err := Open(filepath.Join(t.TempDir(), "config.sqlite"), []string{"g"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	before, _, err := repo.Current(ctx, "g")
	if err != nil {
		t.Fatal(err)
	}
	draft := model.Configuration{Name: "新名称", GatewayID: "g", ReportInterval: 2300}
	if _, err := repo.SaveDraft(ctx, "g", draft); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.db.ExecContext(ctx, `CREATE TRIGGER fail_delete BEFORE DELETE ON gateway_drafts
		BEGIN SELECT RAISE(ABORT, 'draft deletion failed'); END`); err != nil {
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

func TestDisplayScaleMigrationAndPublish(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "config.sqlite")
	repo, err := Open(path, []string{"g"})
	if err != nil {
		t.Fatal(err)
	}
	var config model.Configuration
	err = json.Unmarshal([]byte(`{"name":"G","gatewayId":"g","devices":[{"id":"d","communication":[{"protocol":"MQTT","config":{"broker":"tcp://broker.test:1883","clientId":"worker","timeout":1000},"properties":[{"id":"p","config":{"topic":"a","payloadType":"json","valuePath":"$.value"}}]}]}]}`), &config)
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
	if _, err := repo.db.Exec("ALTER TABLE properties DROP COLUMN display_scale"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	repo, err = Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	view, _, err := repo.Current(ctx, "g")
	if err != nil || view.Config.Devices[0].Communication[0].Properties[0].Scale() != 1 {
		t.Fatalf("migration: %v, %v", view, err)
	}
	point := &config.Devices[0].Communication[0].Properties[0]
	for _, scale := range []float64{0, 0.001, math.MaxFloat64} {
		point.DisplayScale = &scale
		v, err := publish()
		if err != nil || v.Version != original.Version || *v.Config.Devices[0].Communication[0].Properties[0].DisplayScale != scale || len(v.Changes) != 1 || !strings.HasSuffix(v.Changes[0], ".displayScale") {
			t.Fatalf("scale %g: %+v, %v", scale, v, err)
		}
	}
	scale := -1.0
	point.DisplayScale = &scale
	if _, err := publish(); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("invalid scale %g: %v", scale, err)
	}
}

func TestUpgradeFloat32ScaleConstraint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.sqlite")
	repo, err := Open(path, []string{"g"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.db.Exec(`ALTER TABLE properties DROP COLUMN display_scale;
 ALTER TABLE properties ADD COLUMN display_scale REAL NOT NULL DEFAULT 1 CHECK(display_scale BETWEEN 0 AND 3.4028234663852886e38);
 INSERT INTO devices VALUES('d','g',1,'');
 INSERT INTO communications VALUES('g','c','d','MQTT','{}');
 INSERT INTO properties VALUES('d','p','c',1,'','',NULL,'float32',1,'{}',0.0010000000474974513)`)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Close(); err != nil {
		t.Fatal(err)
	}
	repo, err = Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	var scale float64
	if err = repo.db.QueryRow("SELECT display_scale FROM properties").Scan(&scale); err != nil || scale != float64(float32(0.001)) {
		t.Fatalf("旧乘数 %g, %v", scale, err)
	}
	if _, err = repo.db.Exec("UPDATE properties SET display_scale=?", math.MaxFloat64); err != nil {
		t.Fatal(err)
	}
}
