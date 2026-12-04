package application

import (
	"context"

	"github.com/juanji0369/digital-twin-platform/app/internal/configuration/domain"
)

type PublishedReader interface {
	Current(context.Context, string) (domain.View, domain.ConfigurationObjectsByID, error)
}

type Queries struct {
	repo PublishedReader
}

func NewQueries(repo PublishedReader) *Queries {
	return &Queries{repo: repo}
}

// PublishedSnapshot 读取同一事务快照中的完整配置与对象版本，用于网关同步。
func (q *Queries) PublishedSnapshot(ctx context.Context, id string) (domain.View, domain.ConfigurationObjectsByID, error) {
	return q.repo.Current(ctx, id)
}

func (q *Queries) GatewayDelta(ctx context.Context, id string, base uint64) (domain.Delta, error) {
	// 先从同一事务快照取出发布配置和对象版本，再按网关携带的本地版本计算差异。
	view, objectsByID, err := q.PublishedSnapshot(ctx, id)
	if err != nil {
		return domain.Delta{}, err
	}
	return domain.PublishedDelta(base, view, objectsByID), nil
}
