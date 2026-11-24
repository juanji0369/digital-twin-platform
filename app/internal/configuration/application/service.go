package application

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type Runtime interface {
	Register(string, domain.View, [sha256.Size]byte)
	Rotate(string, [sha256.Size]byte)
	Remove(string)
	InstanceID(string) string
	ApplyConfiguration(string, domain.View, bool)
}

type RecordOperation func(kind, gateway string, details any)

type Service struct {
	repo    domain.Repository
	runtime Runtime
	audit   RecordOperation
	writes  chan func()
	stop    chan struct{}
	done    chan struct{}
}

func New(repo domain.Repository, runtime Runtime, audit RecordOperation) *Service {
	s := &Service{repo: repo, runtime: runtime, audit: audit, writes: make(chan func()), stop: make(chan struct{}), done: make(chan struct{})}
	// 一次处理一个写请求。前一次发布完成写库和内存更新后，才取出下一次操作。
	go func() {
		defer close(s.done)
		for {
			select {
			case <-s.stop:
				return
			case handle := <-s.writes:
				handle()
			}
		}
	}()
	return s
}
func (s *Service) Close() { close(s.stop); <-s.done }

func submit[T any](ctx context.Context, s *Service, id, operation string, handle func() (T, error)) (T, error) {
	type response struct {
		value T
		err   error
	}
	var zero T
	// 回复通道留一个空位。即使 HTTP 请求已取消，写入协程也能放下结果，继续处理下一个请求。
	reply := make(chan response, 1)
	request := func() {
		defer func() {
			// 把本次操作的异常记入审计并回复调用方，让后面的写请求仍能被处理。
			if failure := recover(); failure != nil {
				err := fmt.Errorf("配置请求处理失败: %v", failure)
				s.audit("runtime.internalError", id, map[string]string{"operation": operation, "message": err.Error()})
				reply <- response{zero, err}
			}
		}()
		if err := ctx.Err(); err != nil {
			reply <- response{zero, err}
			return
		}
		item, err := handle()
		s.recordStorageError(id, "write", err)
		reply <- response{item, err}
	}
	// 请求先等进入写队列，再单独等结果。这两个阶段都可以响应 HTTP 请求取消。
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case <-s.stop:
		return zero, context.Canceled
	case s.writes <- request:
	}
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case r := <-reply:
		return r.value, r.err
	}
}

func (s *Service) recordStorageError(id, operation string, err error) {
	// 过滤取消、超时和预期业务错误，剩余异常才作为配置存储故障写入审计。
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, domain.ErrInvalid) || errors.Is(err, domain.ErrInvalidGateway) || errors.Is(err, domain.ErrGatewayExists) ||
		errors.Is(err, domain.ErrGatewayNotFound) || errors.Is(err, domain.ErrNoDraft) || errors.Is(err, ErrGatewayReplaced) {
		return
	}
	s.audit("runtime.storageError", id, map[string]string{"database": "configuration.sqlite", "operation": operation, "message": err.Error()})
}

func (s *Service) Published(ctx context.Context, id string) (domain.View, error) {
	view, _, err := s.repo.Current(ctx, id)
	s.recordStorageError(id, "read", err)
	return view, err
}

type DraftView struct {
	domain.View
	HasDraft bool `json:"hasDraft"`
}

func (s *Service) Draft(ctx context.Context, id string) (DraftView, error) {
	view, exists, err := s.repo.Draft(ctx, id)
	s.recordStorageError(id, "read", err)
	return DraftView{view, exists}, err
}

func (s *Service) SaveDraft(ctx context.Context, id string, config model.Configuration) (uint64, error) {
	return submit(ctx, s, id, "saveDraft", func() (uint64, error) {
		view, err := s.repo.SaveDraft(ctx, id, config)
		return view.Version, err
	})
}

func (s *Service) DiscardDraft(ctx context.Context, id string) (DraftView, error) {
	return submit(ctx, s, id, "discardDraft", func() (DraftView, error) {
		view, _, err := s.repo.DiscardDraft(ctx, id)
		return DraftView{view, false}, err
	})
}

func (s *Service) Publish(ctx context.Context, id string) (uint64, error) {
	return submit(ctx, s, id, "publishConfig", func() (uint64, error) {
		view, changed, newVersion, err := s.repo.Publish(ctx, id)
		// 发布事务成功且内容有变化时，才刷新内存配置并记录发生变化的字段。
		if err == nil && changed {
			s.runtime.ApplyConfiguration(id, view, newVersion)
			s.audit("config.publish", id, map[string]any{"version": view.Version, "changedPaths": view.Changes})
		}
		return view.Version, err
	})
}
