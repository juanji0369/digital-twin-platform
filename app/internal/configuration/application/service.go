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

type DraftView struct {
	domain.View
	HasDraft bool `json:"hasDraft"`
}

func (s *Service) Draft(ctx context.Context, id string) (DraftView, error) {
	view, exists, err := s.repo.Draft(ctx, id)
	return DraftView{view, exists}, err
}

func (s *Service) SaveDraft(ctx context.Context, id string, config model.Configuration) (uint64, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	view, err := s.repo.SaveDraft(ctx, id, config)
	return view.Version, err
}

func (s *Service) DiscardDraft(ctx context.Context, id string) (DraftView, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	view, _, err := s.repo.DiscardDraft(ctx, id)
	return DraftView{view, false}, err
}

func (s *Service) Publish(ctx context.Context, id, actor string) (uint64, error) {
	s.writes.Lock()
	view, changed, newVersion, err := s.repo.Publish(ctx, id)
	if err == nil && changed {
		s.runtime.ApplyConfiguration(id, view, newVersion)
	}
	s.writes.Unlock()
	if err == nil && changed {
		s.audit(ctx, id, "config.published", actor, view.Version, view.Changes)
	}
	return view.Version, err
}
