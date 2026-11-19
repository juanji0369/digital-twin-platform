package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/audit"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/application"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	conf "github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/infrastructure"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/connectivity"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const cookieName = "monitoring_session"

type authenticator interface {
	Authenticate(context.Context, string, string) (bool, error)
}

type session struct {
	username string
	expires  time.Time
	done     chan struct{}
}

type API struct {
	repo          *conf.Repository
	publishing    *application.Publishing
	rpc           *connectivity.Server
	events        *records.Store
	gatewayWrites sync.Mutex
	users         authenticator
	mu            sync.Mutex
	sessions      map[string]*session
}

func New(repo *conf.Repository, publishing *application.Publishing, rpc *connectivity.Server, events *records.Store, users authenticator) *API {
	return &API{repo: repo, publishing: publishing, rpc: rpc, events: events, users: users, sessions: map[string]*session{}}
}

func (a *API) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/session/login", a.login)
	mux.HandleFunc("GET /api/session", a.session)
	mux.HandleFunc("POST /api/session/logout", a.logout)
	mux.HandleFunc("GET /api/gateways", a.authenticated(a.gateways))
	mux.HandleFunc("POST /api/gateways", a.authenticated(a.createGateway))
	mux.HandleFunc("PATCH /api/gateways/{gatewayId}", a.authenticated(a.renameGateway))
	mux.HandleFunc("DELETE /api/gateways/{gatewayId}", a.authenticated(a.deleteGateway))
	mux.HandleFunc("POST /api/gateways/{gatewayId}/token", a.authenticated(a.rotateGateway))
	mux.HandleFunc("GET /api/ws", a.websocket)
	mux.HandleFunc("GET /api/gateway/{gatewayId}/config", a.gateway(a.published))
	mux.HandleFunc("GET /api/gateway/{gatewayId}/config/draft", a.gateway(a.draft))
	mux.HandleFunc("PUT /api/gateway/{gatewayId}/config/draft", a.gateway(a.save))
	mux.HandleFunc("DELETE /api/gateway/{gatewayId}/config/draft", a.gateway(a.discardDraft))
	mux.HandleFunc("POST /api/gateway/{gatewayId}/config/publish", a.gateway(a.publish))
	mux.HandleFunc("GET /api/gateway/{gatewayId}/status", a.gateway(a.runtime))
	mux.HandleFunc("GET /api/gateway/{gatewayId}/history", a.gateway(a.history))
	mux.HandleFunc("GET /api/gateway/{gatewayId}/status-history", a.gateway(a.statusHistory))
	mux.HandleFunc("GET /api/gateway/{gatewayId}/events", a.gateway(a.eventPage))
}

func respond(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	body := map[string]any{"code": code}
	if code == 200 {
		body["data"] = data
	} else {
		body["message"] = data
	}
	_ = json.NewEncoder(w).Encode(body)
}

func parse(w http.ResponseWriter, r *http.Request, limit int64, dst any) error {
	defer r.Body.Close()
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if d.Decode(&trailing) != io.EOF {
		return errors.New("请求必须包含单个 JSON 对象")
	}
	return nil
}

func (a *API) current(r *http.Request) *session {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[c.Value]
	if s != nil && !time.Now().Before(s.expires) {
		close(s.done)
		delete(a.sessions, c.Value)
		return nil
	}
	return s
}

func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Scheme == "https" && u.Host == r.Host
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		respond(w, 403, "来源不受信任")
		return
	}
	var input struct {
		Username string
		Password string
	}
	if err := parse(w, r, 8192, &input); err != nil {
		respond(w, 400, "登录参数非法")
		return
	}
	valid, err := a.users.Authenticate(r.Context(), input.Username, input.Password)
	if err != nil {
		result(w, nil, err)
		return
	}
	if !valid {
		respond(w, 401, "账号或密码错误")
		return
	}
	id := model.ID() + model.ID()
	expires := time.Now().Add(8 * time.Hour)
	a.mu.Lock()
	for key, s := range a.sessions {
		if !time.Now().Before(s.expires) {
			close(s.done)
			delete(a.sessions, key)
		}
	}
	if old, err := r.Cookie(cookieName); err == nil {
		if s := a.sessions[old.Value]; s != nil {
			close(s.done)
			delete(a.sessions, old.Value)
		}
	}
	a.sessions[id] = &session{username: input.Username, expires: expires, done: make(chan struct{})}
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: id, Path: "/", Expires: expires, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	respond(w, 200, map[string]string{"username": input.Username})
}

func (a *API) session(w http.ResponseWriter, r *http.Request) {
	s := a.current(r)
	if s == nil {
		respond(w, 401, "请先登录")
		return
	}
	respond(w, 200, map[string]string{"username": s.username})
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		respond(w, 403, "来源不受信任")
		return
	}
	if c, err := r.Cookie(cookieName); err == nil {
		a.mu.Lock()
		if s := a.sessions[c.Value]; s != nil {
			close(s.done)
			delete(a.sessions, c.Value)
		}
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	respond(w, 200, struct{}{})
}

func (a *API) authenticated(next func(http.ResponseWriter, *http.Request, *session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !sameOrigin(r) {
			respond(w, 403, "来源不受信任")
			return
		}
		s := a.current(r)
		if s == nil {
			respond(w, 401, "请先登录")
			return
		}
		next(w, r, s)
	}
}

func (a *API) gateway(next func(http.ResponseWriter, *http.Request, *session, string)) http.HandlerFunc {
	return a.authenticated(func(w http.ResponseWriter, r *http.Request, s *session) {
		id := r.PathValue("gatewayId")
		if a.rpc.View(id) == nil {
			respond(w, 404, "网关不存在")
			return
		}
		next(w, r, s, id)
	})
}

func result(w http.ResponseWriter, data any, err error) {
	switch {
	case err == nil:
		respond(w, 200, data)
	case errors.Is(err, conf.ErrInvalid):
		respond(w, 400, err.Error())
	case errors.Is(err, conf.ErrNoDraft), errors.Is(err, conf.ErrGatewayExists):
		respond(w, 409, err.Error())
	case errors.Is(err, records.ErrFilter):
		respond(w, 400, err.Error())
	case errors.Is(err, sql.ErrNoRows):
		respond(w, 404, "查询目标不存在")
	default:
		switch status.Code(err) {
		case codes.InvalidArgument:
			respond(w, 400, status.Convert(err).Message())
		case codes.DeadlineExceeded:
			respond(w, 504, "等待网关结果超时")
		case codes.Unavailable:
			respond(w, 503, "网关离线或暂不可用")
		case codes.ResourceExhausted:
			respond(w, 429, "处理资源不足")
		default:
			slog.Error("API 请求处理失败", "error", err)
			respond(w, 500, "服务端处理失败")
		}
	}
}

type draftView struct {
	domain.View
	HasDraft bool `json:"hasDraft"`
}

func (a *API) draft(w http.ResponseWriter, r *http.Request, _ *session, id string) {
	v, hasDraft, err := a.repo.Draft(r.Context(), id)
	result(w, draftView{View: v, HasDraft: hasDraft}, err)
}
func (a *API) published(w http.ResponseWriter, r *http.Request, _ *session, id string) {
	v, _, e := a.repo.Current(r.Context(), id)
	result(w, v, e)
}
func (a *API) runtime(w http.ResponseWriter, _ *http.Request, _ *session, id string) {
	view := a.rpc.View(id)
	if view == nil {
		respond(w, 404, "网关不存在")
		return
	}
	respond(w, 200, view.Status())
}

func (a *API) save(w http.ResponseWriter, r *http.Request, s *session, id string) {
	var c model.Configuration
	if err := parse(w, r, 16<<20, &c); err != nil {
		respond(w, 400, "配置 JSON 非法")
		return
	}
	a.gatewayWrites.Lock()
	v, err := a.repo.SaveDraft(r.Context(), id, c)
	a.gatewayWrites.Unlock()
	if err == nil {
		a.log(id, "config.draft.saved", s.username, v.Version, v.Changes)
	}
	result(w, draftView{View: v, HasDraft: true}, err)
}

func (a *API) discardDraft(w http.ResponseWriter, r *http.Request, s *session, id string) {
	a.gatewayWrites.Lock()
	v, deleted, err := a.repo.DiscardDraft(r.Context(), id)
	a.gatewayWrites.Unlock()
	if err == nil && deleted {
		a.log(id, "config.draft.discarded", s.username, v.Version, nil)
	}
	result(w, draftView{View: v}, err)
}

func (a *API) publish(w http.ResponseWriter, r *http.Request, s *session, id string) {
	// SQLite 提交和更新运行视图期间，网关必须保持登记。
	a.gatewayWrites.Lock()
	v, changed, err := a.publishing.Publish(r.Context(), id)
	a.gatewayWrites.Unlock()
	if err == nil && changed {
		a.log(id, "config.published", s.username, v.Version, v.Changes)
	}
	result(w, v, err)
}

func (a *API) log(id, operation, actor string, version uint64, changes []domain.ItemChange) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	details := map[string]any{"operation": operation, "username": actor, "version": version}
	if len(changes) > 0 {
		details["changes"] = changes
	}
	if err := audit.Local(ctx, a.events, "app.operation", id, details); err != nil {
		slog.Error("操作事件写入失败", "gateway", id, "operation", operation, "error", err)
	}
}

func filter(r *http.Request) (records.Filter, error) {
	q := r.URL.Query()
	from, e1 := strconv.ParseUint(q.Get("from"), 10, 64)
	to, e2 := strconv.ParseUint(q.Get("to"), 10, 64)
	size, e3 := strconv.ParseUint(q.Get("pageSize"), 10, 32)
	if e1 != nil || e2 != nil || e3 != nil || from >= to || size == 0 || size > 1000 {
		return records.Filter{}, records.ErrFilter
	}
	return records.Filter{From: from, To: to, Size: uint32(size), Cursor: q.Get("cursor")}, nil
}

func (a *API) history(w http.ResponseWriter, r *http.Request, _ *session, id string) {
	f, err := filter(r)
	f.Device = r.URL.Query().Get("deviceId")
	f.Properties = r.URL.Query()["propertyId"]
	slices.Sort(f.Properties)
	if err != nil || f.Device == "" || slices.Contains(f.Properties, "") {
		result(w, nil, records.ErrFilter)
		return
	}
	response, err := a.rpc.Call(r.Context(), id, &pb.AppMessage{RequestId: model.ID(), Body: &pb.AppMessage_HistoryReq{
		HistoryReq: &pb.HistoryReq{DeviceId: f.Device, PropertyIds: f.Properties, From: f.From, To: f.To, PageSize: f.Size, Cursor: f.Cursor, Timestamp: model.Now()}}})
	if err != nil {
		result(w, nil, err)
		return
	}
	h := response.GetHistoryResp()
	if h == nil {
		result(w, nil, errors.New("历史响应缺少数据"))
		return
	}
	page := records.Page[records.HistoryRecord]{Data: []records.HistoryRecord{}, NextCursor: h.NextCursor}
	for _, r := range h.Records {
		page.Data = append(page.Data, records.HistoryRecord{ID: r.RecordId, Sample: wire.SampleModel(r.Sample), StoredAt: r.StoredAt})
	}
	result(w, page, nil)
}

func (a *API) statusHistory(w http.ResponseWriter, r *http.Request, _ *session, id string) {
	f, err := filter(r)
	if err != nil {
		result(w, nil, err)
		return
	}
	response, err := a.rpc.Call(r.Context(), id, &pb.AppMessage{RequestId: model.ID(), Body: &pb.AppMessage_StatusHistoryReq{
		StatusHistoryReq: &pb.StatusHistoryReq{From: f.From, To: f.To, PageSize: f.Size, Cursor: f.Cursor, Timestamp: model.Now()}}})
	if err != nil {
		result(w, nil, err)
		return
	}
	h := response.GetStatusHistoryResp()
	if h == nil {
		result(w, nil, errors.New("状态历史响应缺少数据"))
		return
	}
	page := records.Page[records.StatusRecord]{Data: []records.StatusRecord{}, NextCursor: h.NextCursor}
	for _, r := range h.Records {
		item := records.StatusRecord{ID: r.EventId, GatewayID: id, OccurredAt: r.OccurredAt, Version: r.Version, Issues: []model.Issue{},
			Storage: map[string]model.State{}, RequestID: r.RequestId, CompletedAt: r.CompletedAt, Success: r.Success, FailureReason: r.FailureReason, StoredAt: r.StoredAt}
		for _, i := range r.ConnectionIssues {
			item.Issues = append(item.Issues, wire.IssueModel(i))
		}
		for k, s := range r.StorageIssues {
			item.Storage[k] = wire.StateModel(s)
		}
		page.Data = append(page.Data, item)
	}
	result(w, page, nil)
}

func (a *API) eventPage(w http.ResponseWriter, r *http.Request, _ *session, id string) {
	f, err := filter(r)
	if err != nil {
		result(w, nil, err)
		return
	}
	q := r.URL.Query()
	f.Gateway = id
	f.Device = q.Get("deviceId")
	f.Type = q.Get("type")
	if p := q.Get("propertyId"); p != "" {
		f.Properties = []string{p}
	}
	page, err := a.events.Events(r.Context(), f)
	result(w, page, err)
}
