package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"time"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/accounts"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/application"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/connectivity"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const cookieName = "admin_token"

type session struct {
	username string
	expires  time.Time
}

type eventLog interface {
	Publish(kind, gateway string, details any)
	Events(context.Context, records.Filter) (records.Page[records.Event], error)
}

type API struct {
	config          *application.Service
	gatewaysService *connectivity.Service
	events          eventLog
	users           *accounts.Store
}

func New(config *application.Service, sessions *connectivity.Service, events eventLog, users *accounts.Store) *API {
	return &API{config: config, gatewaysService: sessions, events: events, users: users}
}

func (a *API) Register(mux *http.ServeMux) {
	register := func(pattern string, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, a.auditHTTP(handler))
	}
	register("POST /api/management/login", a.login)
	register("GET /api/management/session", a.session)
	register("POST /api/management/logout", a.logout)
	register("GET /api/gateways", a.authenticated(a.gateways))
	register("POST /api/gateways", a.authenticated(a.createGateway))
	register("PATCH /api/gateways/{gatewayId}", a.authenticated(a.renameGateway))
	register("DELETE /api/gateways/{gatewayId}", a.authenticated(a.deleteGateway))
	register("POST /api/gateways/{gatewayId}/token", a.authenticated(a.rotateGateway))
	register("GET /api/events", a.authenticated(func(w http.ResponseWriter, r *http.Request, s *session) { a.eventPage(w, r, s, "") }))
	register("GET /api/dashboard/gateways/{gatewayId}/properties", a.properties)
	register("GET /api/ws", a.websocket)
	register("GET /api/gateway/{gatewayId}/config", a.gateway(a.published))
	register("GET /api/gateway/{gatewayId}/config/draft", a.gateway(a.draft))
	register("PUT /api/gateway/{gatewayId}/config/draft", a.gateway(a.save))
	register("DELETE /api/gateway/{gatewayId}/config/draft", a.gateway(a.discardDraft))
	register("POST /api/gateway/{gatewayId}/config/publish", a.gateway(a.publish))
	register("GET /api/gateway/{gatewayId}/status", a.gateway(a.runtime))
	register("GET /api/gateway/{gatewayId}/logs/files", a.gateway(a.logFiles))
	register("GET /api/gateway/{gatewayId}/logs", a.gateway(a.downloadLog))
	register("GET /api/gateway/{gatewayId}/history", a.gateway(a.history))
	register("GET /api/gateway/{gatewayId}/status-history", a.gateway(a.statusHistory))
	register("GET /api/gateway/{gatewayId}/events", a.gateway(a.eventPage))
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
	username, expires, valid := a.users.Verify(c.Value)
	if !valid {
		return nil
	}
	return &session{username: username, expires: expires}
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
	token, expires, err := a.users.Login(input.Username, input.Password)
	if err != nil {
		result(w, nil, err)
		return
	}
	if token == "" {
		respond(w, 401, "账号或密码错误")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/api", Expires: expires, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	respond(w, 200, struct{}{})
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
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/api", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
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
		if a.gatewaysService.View(id) == nil {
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
	case errors.Is(err, domain.ErrInvalid), errors.Is(err, domain.ErrInvalidGateway):
		respond(w, 400, err.Error())
	case errors.Is(err, domain.ErrNoDraft), errors.Is(err, domain.ErrGatewayExists), errors.Is(err, application.ErrDraftConflict), errors.Is(err, application.ErrGatewayReplaced):
		respond(w, 409, err.Error())
	case errors.Is(err, connectivity.ErrGatewayOffline):
		respond(w, 503, "网关离线或暂不可用")
	case errors.Is(err, records.ErrFilter):
		respond(w, 400, err.Error())
	case errors.Is(err, domain.ErrGatewayNotFound):
		respond(w, 404, err.Error())
	default:
		switch status.Code(err) {
		case codes.NotFound:
			respond(w, 404, "文件不存在")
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

const draftRevisionHeader = "X-Draft-Revision"

func (a *API) draft(w http.ResponseWriter, r *http.Request, _ *session, id string) {
	v, err := a.config.Draft(r.Context(), id)
	result(w, v, err)
}

func (a *API) published(w http.ResponseWriter, r *http.Request, _ *session, id string) {
	v, e := a.config.Published(r.Context(), id)
	result(w, v, e)
}
func (a *API) runtime(w http.ResponseWriter, r *http.Request, _ *session, id string) {
	v, err := a.gatewaysService.Runtime(r.Context(), id)
	if err != nil {
		result(w, nil, err)
		return
	}
	respond(w, 200, records.SnapshotRecord(id, model.Snapshot{Version: v.Version, Timestamp: v.Timestamp, Status: wire.RuntimeModel(v.Status)}))
}
func (a *API) save(w http.ResponseWriter, r *http.Request, s *session, id string) {
	var c model.Configuration
	if err := parse(w, r, 16<<20, &c); err != nil {
		respond(w, 400, "配置 JSON 非法")
		return
	}
	v, err := a.config.SaveDraft(r.Context(), id, r.Header.Get(draftRevisionHeader), c)
	result(w, v, err)
}

func (a *API) discardDraft(w http.ResponseWriter, r *http.Request, s *session, id string) {
	v, err := a.config.DiscardDraft(r.Context(), id, r.Header.Get(draftRevisionHeader))
	result(w, v, err)
}

func (a *API) publish(w http.ResponseWriter, r *http.Request, s *session, id string) {
	v, err := a.config.Publish(r.Context(), id, s.username, r.Header.Get(draftRevisionHeader))
	result(w, v, err)
}

func filter(r *http.Request) (records.Filter, error) {
	q := r.URL.Query()
	from, e1 := strconv.ParseUint(q.Get("from"), 10, 64)
	to, e2 := strconv.ParseUint(q.Get("to"), 10, 64)
	size, e3 := strconv.ParseUint(q.Get("pageSize"), 10, 32)
	if e1 != nil || e2 != nil || e3 != nil || from >= to || size == 0 || size > 1000 {
		return records.Filter{}, records.ErrFilter
	}
	page := uint64(1)
	if q.Has("page") {
		var err error
		page, err = strconv.ParseUint(q.Get("page"), 10, 32)
		if err != nil || page == 0 {
			return records.Filter{}, records.ErrFilter
		}
	}
	return records.Filter{From: from, To: to, Size: uint32(size), Page: uint32(page)}, nil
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
	page, err := a.gatewaysService.History(r.Context(), id, f)
	samples := records.Page[model.Sample]{Data: make([]model.Sample, 0, len(page.Data)), Page: page.Page, Size: page.Size, Total: page.Total}
	for _, r := range page.Data {
		samples.Data = append(samples.Data, r.Sample)
	}
	result(w, samples, err)
}

func (a *API) statusHistory(w http.ResponseWriter, r *http.Request, _ *session, id string) {
	f, err := filter(r)
	if err != nil {
		result(w, nil, err)
		return
	}
	page, err := a.gatewaysService.StatusHistory(r.Context(), id, f)
	result(w, page, err)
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

func (a *API) properties(w http.ResponseWriter, r *http.Request) {
	view, err := a.config.Published(r.Context(), r.PathValue("gatewayId"))
	if err != nil {
		result(w, nil, err)
		return
	}
	type point struct {
		ID   string `json:"propertyId"`
		Name string `json:"name"`
	}
	type device struct {
		ID         string  `json:"deviceId"`
		Name       string  `json:"name"`
		Properties []point `json:"properties"`
	}
	items := []device{}
	for _, d := range view.Config.Devices {
		row := device{ID: d.ID, Name: d.Remark}
		if row.Name == "" {
			row.Name = d.ID
		}
		for _, c := range d.Communication {
			for _, p := range c.Properties {
				name := p.Remark
				if name == "" {
					name = p.ID
				}
				row.Properties = append(row.Properties, point{p.ID, name})
			}
		}
		if len(row.Properties) > 0 {
			items = append(items, row)
		}
	}
	respond(w, 200, map[string]any{"devices": items})
}
