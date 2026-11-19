package application

import (
	"context"
	"crypto/sha256"
	"sync"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type Runtime interface {
	Register(string, domain.View, [sha256.Size]byte)
	Rotate(string, [sha256.Size]byte)
	Remove(string)
	Version(string) uint64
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

func (s *Service) Draft(ctx context.Context, id string) (domain.View, bool, error) {
	return s.repo.Draft(ctx, id)
}

func (s *Service) SaveDraft(ctx context.Context, id, actor string, config model.Configuration) (domain.View, error) {
	s.writes.Lock()
	view, err := s.repo.SaveDraft(ctx, id, config)
	s.writes.Unlock()
	if err == nil {
		s.audit(ctx, id, "config.draft.saved", actor, view.Version, nil)
	}
	return view, err
}

func (s *Service) DiscardDraft(ctx context.Context, id, actor string) (domain.View, error) {
	s.writes.Lock()
	view, deleted, err := s.repo.DiscardDraft(ctx, id)
	s.writes.Unlock()
	if err == nil && deleted {
		s.audit(ctx, id, "config.draft.discarded", actor, view.Version, nil)
	}
	return view, err
}

func (s *Service) Publish(ctx context.Context, id, actor string) (domain.View, error) {
	s.writes.Lock()
	view, changed, newVersion, err := s.repo.Publish(ctx, id)
	if err == nil && changed {
		s.runtime.ApplyConfiguration(id, view, newVersion)
	}
	s.writes.Unlock()
	if err == nil && changed {
		var changes any
		if len(view.Changes) > 0 {
			changes = view.Changes
		}
		s.audit(ctx, id, "config.published", actor, view.Version, changes)
	}
	return view, err
}
