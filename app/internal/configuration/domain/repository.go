package domain

import (
	"context"
	"crypto/sha256"
	"errors"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

var (
	ErrInvalid         = errors.New("配置非法")
	ErrInvalidGateway  = errors.New("网关参数非法")
	ErrGatewayExists   = errors.New("网关 ID 已存在")
	ErrGatewayNotFound = errors.New("网关不存在")
	ErrNoDraft         = errors.New("没有已保存的草稿")
)

type Registration struct {
	ID     string
	Name   string
	Digest [sha256.Size]byte
}

// Repository 在一次事务中保存聚合或提交网关登记及其初始配置。
type Repository interface {
	Registrations(context.Context) ([]Registration, error)
	Register(context.Context, Registration) (View, error)
	UpdateRegistration(context.Context, string, string, *[sha256.Size]byte) error
	DeleteRegistration(context.Context, string) error
	Current(context.Context, string) (View, Index, error)
	Draft(context.Context, string) (View, bool, error)
	SaveDraft(context.Context, string, model.Configuration) (View, error)
	DiscardDraft(context.Context, string) (View, bool, error)
	Publish(context.Context, string) (View, bool, bool, error)
}
