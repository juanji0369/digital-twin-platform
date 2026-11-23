package infrastructure

import (
	"path/filepath"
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
