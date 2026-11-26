package connectivity

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
	"io"
	"sync"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/gatewayview"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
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

func (s *Service) SubscribeConfiguration(events *domain.ConfigurationEvents, published func(context.Context, string) (domain.View, error)) {
	events.Registered.Subscribe(func(r domain.GatewayRegistered) { s.Register(r.ID, r.View, r.Digest) })
	events.Rotated.Subscribe(func(r domain.TokenRotated) { s.Rotate(r.ID, r.Digest) })
	events.Deleted.Subscribe(s.Remove)
	applyView := func(p domain.View) {
		if view := s.View(p.Config.GatewayID); view != nil {
			view.SetConfig(p.Version, p.Config)
		}
	}
	events.DisplayChanged.Subscribe(applyView)
	events.Published.Subscribe(func(p domain.GatewayConfigPublished) {
		// 发布事务已经提交；配置写请求串行，读取到的是这次通知对应的已发布视图。
		view, err := published(context.Background(), p.GatewayID)
		if err != nil {
			return
		}
		applyView(view)
		s.Dashboard.RefreshSubscriptions(p.GatewayID)
	})
	events.Published.Subscribe(s.notifyVersion)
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

func (s *Service) notifyVersion(p domain.GatewayConfigPublished) {
	s.mu.Lock()
	st := s.streams[streamKey{p.GatewayID, Versions}]
	s.mu.Unlock()
	if st != nil {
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

func (s *Service) History(ctx context.Context, id string, filter records.Filter) (records.Page[records.HistoryRecord], error) {
	page := records.Page[records.HistoryRecord]{Data: []records.HistoryRecord{}}
	msg := &pb.AppHistoryMessage{Body: &pb.AppHistoryMessage_HistoryReq{HistoryReq: &pb.HistoryReq{DeviceId: filter.Device, PropertyIds: filter.Properties, From: filter.From, To: filter.To, Page: filter.Page, PageSize: filter.Size, Timestamp: model.Now()}}}
	err := s.Proxy(ctx, id, History, msg, func(body any) (bool, error) {
		// 历史流同时承载采集历史和状态历史，这里只接受采集历史响应并转换为平台分页格式。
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
		// 逐条核对快照的网关归属，整页通过后才能作为目标网关的状态历史返回。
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

// PublishSamples 与更换、关闭采集流共用登记锁。旧流不能在同 ID 网关重新登记后发布迟到批次。
func (s *Service) PublishSamples(st *Stream, version, at uint64, samples []model.Sample) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streams[st.key] != st || st.Context.Err() != nil {
		return
	}
	s.Events.Samples.Publish(gatewayview.SampleBatch{Gateway: st.View, Version: version, Timestamp: at, Samples: samples})
}
