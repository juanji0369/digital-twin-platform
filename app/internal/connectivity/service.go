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

type Service struct {
	publish   PublishEvent
	Dashboard *monitoring.Hub
	streams   map[streamKey]*Stream
	views     map[string]*monitoring.Gateway
	tokens    map[string][sha256.Size]byte
	timeout   time.Duration
	mu        sync.Mutex
}

func New(timeout time.Duration, publish PublishEvent) *Service {
	return &Service{publish: publish, Dashboard: monitoring.NewHub(), streams: make(map[streamKey]*Stream),
		timeout: timeout,
		views:   make(map[string]*monitoring.Gateway),
		tokens:  make(map[string][sha256.Size]byte),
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

func (s *Service) History(ctx context.Context, id string, filter records.Filter) (records.Page[records.HistoryRecord], error) {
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

func (s *Service) StatusHistory(ctx context.Context, id string, filter records.Filter) (records.Page[records.StatusRecord], error) {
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
