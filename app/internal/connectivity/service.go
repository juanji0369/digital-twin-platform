package connectivity

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
	"io"
	"sync"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

var (
	ErrInvalidCredentials = errors.New("网关凭据无效")
	ErrGatewayOffline     = errors.New("网关离线")
)

type Link interface {
	Context() context.Context
	Close()
	NotifyVersion(context.Context, uint64) error
	History(context.Context, records.Filter) (records.Page[records.HistoryRecord], error)
	StatusHistory(context.Context, records.Filter) (records.Page[records.StatusRecord], error)
}

type Session struct {
	id        string
	gatewayID string
	view      *monitoring.Gateway
	link      Link
	notify    chan struct{}
	version   uint64
}

func (s *Session) ID() string                { return s.id }
func (s *Session) View() *monitoring.Gateway { return s.view }

type Service struct {
	Dashboard      *monitoring.Hub
	streams        map[streamKey]*Stream
	views          map[string]*monitoring.Gateway
	tokens         map[string][sha256.Size]byte
	timeout, retry time.Duration
	mu             sync.Mutex
	sessions       map[string]*Session
}

func New(timeout, retry time.Duration) *Service {
	return &Service{Dashboard: monitoring.NewHub(), streams: make(map[streamKey]*Stream),
		timeout:  timeout,
		retry:    retry,
		views:    make(map[string]*monitoring.Gateway),
		tokens:   make(map[string][sha256.Size]byte),
		sessions: make(map[string]*Session),
	}
}

func (s *Service) View(id string) *monitoring.Gateway {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.views[id]
}

func (s *Service) Register(id string, view domain.View, digest [sha256.Size]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.views[id] = monitoring.New(id, view.Version, view.Config)
	s.views[id].AttachDashboard(view.Config.Name, s.Dashboard)
	s.tokens[id] = digest
}

func (s *Service) Version(id string) uint64 {
	if view := s.View(id); view != nil {
		return view.Status().Version
	}
	return 0
}

func (s *Service) InstanceID(id string) string {
	if view := s.View(id); view != nil {
		return view.InstanceID()
	}
	return ""
}

func (s *Service) ApplyConfiguration(id string, view domain.View, newVersion bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.views[id].SetConfig(view.Version, view.Config)
	if st := s.streams[streamKey{id, Versions}]; newVersion && st != nil {
		select {
		case <-st.Notifications:
		default:
		}
		st.Notifications <- view.Version
	}
	if session := s.sessions[id]; newVersion && session != nil && session.version < view.Version {
		session.version = view.Version
		select {
		case session.notify <- struct{}{}:
		default:
		}
	}
}

func (s *Service) Rotate(id string, digest [sha256.Size]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[id] = digest
	s.disconnect(id)
}

func (s *Service) Remove(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disconnect(id)
	if view := s.views[id]; view != nil {
		view.Remove()
	}
	delete(s.tokens, id)
	delete(s.views, id)
}

func (s *Service) disconnect(id string) {
	for key, st := range s.streams {
		if key.gateway == id {
			st.cancel()
			delete(s.streams, key)
			if key.method == Status {
				st.View.Connection(st.ID, "offline")
			}
		}
	}
	if session := s.sessions[id]; session != nil {
		session.link.Close()
		delete(s.sessions, id)
		session.view.Connection(session.id, "offline")
	}
}

func (s *Service) Authenticate(id, token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authenticated(id, token)
}

func (s *Service) authenticated(id, token string) bool {
	want, exists := s.tokens[id]
	got := sha256.Sum256([]byte(token))
	return exists && subtle.ConstantTimeCompare(want[:], got[:]) == 1
}

func (s *Service) Attach(id, token string, link Link) (*Session, error) {
	s.mu.Lock()
	// 发送响应头期间可能轮换凭据或删除网关，登记会话前再次检查。
	if !s.authenticated(id, token) {
		s.mu.Unlock()
		return nil, ErrInvalidCredentials
	}
	view := s.views[id]
	session := &Session{id: model.ID(), gatewayID: id, view: view, link: link, notify: make(chan struct{}, 1)}
	old := s.sessions[id]
	s.sessions[id] = session
	view.Connection(session.id, "online")
	s.mu.Unlock()
	if old != nil {
		old.link.Close()
	}
	go s.sendVersions(session)
	return session, nil
}

func (s *Service) Detach(session *Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions[session.gatewayID] == session {
		s.disconnect(session.gatewayID)
	}
}

func (s *Service) current(id string) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[id]
}

func (s *Service) History(ctx context.Context, id string, filter records.Filter) (records.Page[records.HistoryRecord], error) {
	if s.current(id) == nil {
		page := records.Page[records.HistoryRecord]{Data: []records.HistoryRecord{}}
		msg := &pb.AppHistoryMessage{Body: &pb.AppHistoryMessage_HistoryReq{HistoryReq: &pb.HistoryReq{DeviceId: filter.Device, PropertyIds: filter.Properties, From: filter.From, To: filter.To, Page: filter.Page, PageSize: filter.Size, Timestamp: model.Now()}}}
		err := s.Proxy(ctx, id, History, msg, func(body any) (bool, error) {
			h := body.(*pb.GatewayHistoryMessage).GetHistoryResp()
			if h == nil {
				return true, io.ErrUnexpectedEOF
			}
			page.Page = h.Page
			page.Size = h.PageSize
			page.Total = h.Total
			for _, r := range h.List {
				page.Data = append(page.Data, records.HistoryRecord{Sample: wire.SampleModel(r)})
			}
			return true, nil
		})
		return page, err
	}
	session := s.current(id)
	if session == nil {
		return records.Page[records.HistoryRecord]{}, ErrGatewayOffline
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	return session.link.History(ctx, filter)
}

func (s *Service) StatusHistory(ctx context.Context, id string, filter records.Filter) (records.Page[records.StatusRecord], error) {
	if s.current(id) == nil {
		page := records.Page[records.StatusRecord]{Data: []records.StatusRecord{}}
		msg := &pb.AppHistoryMessage{Body: &pb.AppHistoryMessage_StatusHistoryReq{StatusHistoryReq: &pb.StatusHistoryReq{From: filter.From, To: filter.To, Page: filter.Page, PageSize: filter.Size, Timestamp: model.Now()}}}
		err := s.Proxy(ctx, id, History, msg, func(body any) (bool, error) {
			h := body.(*pb.GatewayHistoryMessage).GetStatusHistoryResp()
			if h == nil {
				return true, io.ErrUnexpectedEOF
			}
			page.Page = h.Page
			page.Size = h.PageSize
			page.Total = h.Total
			for _, r := range h.List {
				if r.GatewayId != id {
					return true, io.ErrUnexpectedEOF
				}
				page.Data = append(page.Data, records.SnapshotRecord(id, model.Snapshot{Timestamp: r.Timestamp, Version: r.Version, Status: wire.RuntimeModel(r.Status)}))
			}
			return true, nil
		})
		return page, err
	}
	session := s.current(id)
	if session == nil {
		return records.Page[records.StatusRecord]{}, ErrGatewayOffline
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	return session.link.StatusHistory(ctx, filter)
}

func (s *Service) sendVersions(session *Session) {
	stream := session.link.Context()
	for {
		select {
		case <-stream.Done():
			return
		case <-session.notify:
		}
		for stream.Err() == nil {
			s.mu.Lock()
			version := session.version
			s.mu.Unlock()

			attempt, cancel := context.WithTimeout(stream, s.timeout)
			err := session.link.NotifyVersion(attempt, version)
			cancel()

			s.mu.Lock()
			latest := session.version
			s.mu.Unlock()
			if latest != version {
				continue
			}
			if err == nil {
				break
			}

			timer := time.NewTimer(s.retry)
			select {
			case <-stream.Done():
			case <-session.notify:
			case <-timer.C:
			}
			timer.Stop()
		}
	}
}
