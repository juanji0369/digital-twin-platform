package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type Runtime interface {
	Register(string, domain.View, [sha256.Size]byte)
	Rotate(string, [sha256.Size]byte)
	Remove(string)
	Version(string) uint64
	InstanceID(string) string
	ApplyConfiguration(string, domain.View, bool)
}

type RecordOperation func(ctx context.Context, id, operation, actor string, version uint64, changes any)

type Service struct {
	repo    domain.Repository
	runtime Runtime
	audit   RecordOperation
	// 登记和配置写入串行执行至运行视图更新，避免删除后应用旧配置。
	writes sync.Mutex
}

func New(repo domain.Repository, runtime Runtime, audit RecordOperation) *Service {
	return &Service{repo: repo, runtime: runtime, audit: audit}
}

func (s *Service) Published(ctx context.Context, id string) (domain.View, error) {
	view, _, err := s.repo.Current(ctx, id)
	return view, err
}

var ErrDraftConflict = errors.New("草稿已在其他窗口变更，请先处理冲突")

type DraftView struct {
	domain.View
	HasDraft bool   `json:"hasDraft"`
	Revision string `json:"revision"`
}

func (s *Service) draftView(id string, view domain.View, hasDraft bool) (DraftView, error) {
	raw, err := json.Marshal(view)
	if err != nil {
		return DraftView{}, err
	}
	// 登记实例隔离同 ID 重建；发布版本和草稿内容共同确定编辑基线。
	hash := sha256.New()
	hash.Write([]byte(s.runtime.InstanceID(id)))
	flag := byte(0)
	if hasDraft {
		flag = 1
	}
	hash.Write([]byte{flag})
	hash.Write(raw)
	return DraftView{View: view, HasDraft: hasDraft, Revision: hex.EncodeToString(hash.Sum(nil))}, nil
}

func (s *Service) Draft(ctx context.Context, id string) (DraftView, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	return s.readDraft(ctx, id)
}

func (s *Service) readDraft(ctx context.Context, id string) (DraftView, error) {
	view, hasDraft, err := s.repo.Draft(ctx, id)
	if err != nil {
		return DraftView{}, err
	}
	return s.draftView(id, view, hasDraft)
}

func (s *Service) checkDraft(ctx context.Context, id, expected string) error {
	if expected == "" {
		return nil
	}
	draft, err := s.readDraft(ctx, id)
	if err == nil && draft.Revision != expected {
		return ErrDraftConflict
	}
	return err
}

func (s *Service) SaveDraft(ctx context.Context, id, actor, expected string, config model.Configuration) (DraftView, error) {
	s.writes.Lock()
	if err := s.checkDraft(ctx, id, expected); err != nil {
		s.writes.Unlock()
		return DraftView{}, err
	}
	view, err := s.repo.SaveDraft(ctx, id, config)
	var result DraftView
	if err == nil {
		result, err = s.draftView(id, view, true)
	}
	s.writes.Unlock()
	if err == nil {
		s.audit(ctx, id, "config.draft.saved", actor, view.Version, nil)
	}
	return result, err
}

func (s *Service) DiscardDraft(ctx context.Context, id, actor, expected string) (DraftView, error) {
	s.writes.Lock()
	if err := s.checkDraft(ctx, id, expected); err != nil {
		s.writes.Unlock()
		return DraftView{}, err
	}
	view, deleted, err := s.repo.DiscardDraft(ctx, id)
	var result DraftView
	if err == nil {
		result, err = s.draftView(id, view, false)
	}
	s.writes.Unlock()
	if err == nil && deleted {
		s.audit(ctx, id, "config.draft.discarded", actor, view.Version, nil)
	}
	return result, err
}

func (s *Service) Publish(ctx context.Context, id, actor, expected string) (DraftView, error) {
	s.writes.Lock()
	draft, err := s.readDraft(ctx, id)
	if err == nil && expected != "" && draft.Revision != expected {
		err = ErrDraftConflict
	}
	if err == nil && !draft.HasDraft {
		err = domain.ErrNoDraft
	}
	if err != nil {
		s.writes.Unlock()
		return DraftView{}, err
	}
	view, changed, newVersion, err := s.repo.Publish(ctx, id)
	if err == nil && changed {
		s.runtime.ApplyConfiguration(id, view, newVersion)
	}
	// 发布保留草稿原文，标识使用保留的草稿内容和新的发布版本。
	var result DraftView
	if err == nil {
		draft.Version = view.Version
		result, err = s.draftView(id, draft.View, true)
		result.View = view
	}
	s.writes.Unlock()
	if err == nil && changed {
		var changes any
		if len(view.Changes) > 0 {
			changes = view.Changes
		}
		s.audit(ctx, id, "config.published", actor, view.Version, changes)
	}
	return result, err
}
