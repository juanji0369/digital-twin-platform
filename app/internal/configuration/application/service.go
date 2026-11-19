package application

import (
	"context"
	"sync"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
)

type Publisher interface {
	Publish(context.Context, string) (domain.View, bool, bool, error)
}

type Publishing struct {
	repo      Publisher
	ports     sync.Map
	onPublish func(string, domain.View, bool)
}

func New(repo Publisher, onPublish func(string, domain.View, bool)) *Publishing {
	return &Publishing{repo: repo, onPublish: onPublish}
}

func (p *Publishing) Publish(ctx context.Context, id string) (domain.View, bool, error) {
	port, _ := p.ports.LoadOrStore(id, &sync.Mutex{})
	lock := port.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()
	view, changed, newVersion, err := p.repo.Publish(ctx, id)
	if err == nil && changed {
		p.onPublish(id, view, newVersion)
	}
	return view, changed, err
}
