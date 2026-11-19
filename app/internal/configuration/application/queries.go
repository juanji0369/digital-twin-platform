package application

import (
	"context"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
)

type PublishedReader interface {
	Current(context.Context, string) (domain.View, domain.Index, error)
}

type Queries struct {
	repo PublishedReader
}

func NewQueries(repo PublishedReader) *Queries {
	return &Queries{repo: repo}
}

// PublishedSnapshot 读取同一事务快照中的完整配置与对象版本，用于网关同步。
func (q *Queries) PublishedSnapshot(ctx context.Context, id string) (domain.View, domain.Index, error) {
	return q.repo.Current(ctx, id)
}
