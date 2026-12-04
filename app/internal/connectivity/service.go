package connectivity

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"sync"
	"time"

	"github.com/juanji0369/digital-twin-platform/app/internal/configuration/domain"
	"github.com/juanji0369/digital-twin-platform/app/internal/gatewayview"
)

var (
	ErrInvalidCredentials = errors.New("网关凭据无效")
	ErrGatewayOffline     = errors.New("网关离线")
)

type Service struct {
	Events    gatewayview.GatewayEvents
	publish   PublishEvent
	Dashboard *gatewayview.Hub
	streams   map[streamKey]*Stream
	views     map[string]*gatewayview.Gateway
	tokens    map[string][sha256.Size]byte
	timeout   time.Duration
	mu        sync.Mutex
}

func New(timeout time.Duration, publish PublishEvent, onDelta func(gatewayview.StateDelta)) *Service {
	service := &Service{publish: publish, Dashboard: gatewayview.NewHub(), streams: make(map[streamKey]*Stream),
		timeout: timeout,
		views:   make(map[string]*gatewayview.Gateway),
		tokens:  make(map[string][sha256.Size]byte),
	}
	service.Events.TrackState()
	service.Dashboard.SubscribeEvents(&service.Events)
	if onDelta != nil {
		service.Events.Changes.Subscribe(onDelta)
	}
	return service
}

func (s *Service) SubscribeConfiguration(events *domain.ConfigurationEvents) {
	events.Registered.Subscribe(func(r domain.GatewayRegistered) { s.Register(r.ID, r.View, r.Digest) })
	events.Rotated.Subscribe(func(r domain.TokenRotated) { s.Rotate(r.ID, r.Digest) })
	events.Deleted.Subscribe(s.Remove)
	events.Published.Subscribe(s.applyPublished)
}

func (s *Service) View(id string) *gatewayview.Gateway {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.views[id]
}

func (s *Service) Register(id string, view domain.View, digest [sha256.Size]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// 新登记的网关即使还没建立 gRPC 流，也要先在大屏上显示初始摘要。
	s.views[id] = gatewayview.New(id, view.Version, view.Config, &s.Events)
	s.tokens[id] = digest
}

func (s *Service) applyPublished(p domain.GatewayConfigPublished) {
	s.mu.Lock()
	defer s.mu.Unlock()
	view := s.views[p.GatewayID]
	if view == nil {
		return
	}
	// 先用已提交的配置更新历史和展示索引，再通知网关切换版本。
	view.SetConfig(p.Version, p.Config)
	if st := s.streams[streamKey{p.GatewayID, Versions}]; p.VersionAdvanced && st != nil {
		st.queueVersion(p.Version)
	}
}

func (s *Service) Rotate(id string, digest [sha256.Size]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[id] = digest
	// 换发凭据后取消已认证的流，网关重连时须用新凭据验证。
	s.disconnect(id)
}

func (s *Service) Remove(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// 先结束已有流，再移除大屏视图和凭据。之后网关无法用原凭据重新接入。
	s.disconnect(id)
	if view := s.views[id]; view != nil {
		view.Remove()
	}
	delete(s.tokens, id)
	delete(s.views, id)
}

func (s *Service) disconnect(id string) {
	// 撤销某个网关时关闭它的每种业务流，状态流还负责刷新大屏的离线状态。
	for key, st := range s.streams {
		if key.gateway == id {
			st.cancel()
			delete(s.streams, key)
			if key.method == Status {
				s.Events.Sessions.Publish(gatewayview.SessionChange{Gateway: st.View, Session: st.ID, State: "offline"})
			}
		}
	}
}

func (s *Service) Authenticate(id, token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authenticated(id, token)
}

func (s *Service) authenticated(id, token string) bool {
	// 对来访凭据取同样的摘要，再用恒定时间比较判断是否匹配。
	want, exists := s.tokens[id]
	got := sha256.Sum256([]byte(token))
	return exists && subtle.ConstantTimeCompare(want[:], got[:]) == 1
}

// 在流登记锁内提交消息，使替换、撤销和上报具有确定的先后顺序。
func (s *Service) WithCurrent(st *Stream, accept func()) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streams[st.key] != st || st.Context.Err() != nil {
		return false
	}
	accept()
	return true
}
