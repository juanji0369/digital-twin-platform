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
	// 注册路由时先接入审计，登录失败、网关不存在等提前返回的结果也能和请求配对。
	register := func(pattern string, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, a.auditHTTP(handler))
	}
	register("POST /api/management/login", a.login)
	register("GET /api/management/session", a.session)
	register("POST /api/management/logout", a.logout)
	register("GET /api/gateways", a.authenticated(a.gateways))
	register("POST /api/gateways", a.authenticated(a.createGateway))
	register("DELETE /api/gateways/{gatewayId}", a.authenticated(a.deleteGateway))
	register("POST /api/gateways/{gatewayId}/token", a.authenticated(a.rotateGateway))
	register("GET /api/events", a.authenticated(a.eventPage))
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
}

func respond(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	// 成功响应把返回值放入 data，失败响应把给用户看的说明放入 message。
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
	// 读完参数后应当到达请求末尾，防止把两个连续的 JSON 对象当成一次操作。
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
	// 浏览器带 Origin 时检查来源是否与当前 HTTPS 站点一致。没有 Origin 的请求继续走各自的入口校验。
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
	// 用仅 HTTPS 可发送且脚本无法读取的 Cookie 保存凭证，浏览器访问 API 时会自动携带。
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
	// 清除 Cookie 时沿用登录时的路径，让浏览器删掉原来的凭证。
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/api", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	respond(w, 200, struct{}{})
}

func (a *API) authenticated(next func(http.ResponseWriter, *http.Request, *session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !sameOrigin(r) {
			respond(w, 403, "来源不受信任")
			return
		}
		// 统一从 Cookie 验证管理员身份，再把登录信息交给具体接口。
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
		// 管理接口先校验身份，再确认目标网关仍在登记列表里。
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
	case errors.Is(err, domain.ErrNoDraft), errors.Is(err, domain.ErrGatewayExists), errors.Is(err, application.ErrGatewayReplaced):
		respond(w, 409, err.Error())
	case errors.Is(err, connectivity.ErrGatewayOffline):
		respond(w, 503, "网关离线或暂不可用")
	case errors.Is(err, records.ErrFilter):
		respond(w, 400, err.Error())
	case errors.Is(err, domain.ErrGatewayNotFound):
		respond(w, 404, err.Error())
	default:
		// 把网关 gRPC 查询错误映射为浏览器可识别的 HTTP 状态码。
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

func (a *API) draft(w http.ResponseWriter, r *http.Request, _ *session, id string) {
	v, err := a.config.Draft(r.Context(), id)
	result(w, v, err)
}

func (a *API) published(w http.ResponseWriter, r *http.Request, _ *session, id string) {
	v, e := a.config.Published(r.Context(), id)
	result(w, v, e)
}
func (a *API) runtime(w http.ResponseWriter, r *http.Request, _ *session, id string) {
	// 详情页按需向网关查询完整状态，再转成浏览器接口使用的快照结构。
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
	v, err := a.config.SaveDraft(r.Context(), id, c)
	result(w, map[string]any{"version": v, "hasDraft": true}, err)
}

func (a *API) discardDraft(w http.ResponseWriter, r *http.Request, s *session, id string) {
	v, err := a.config.DiscardDraft(r.Context(), id)
	result(w, v, err)
}

func (a *API) publish(w http.ResponseWriter, r *http.Request, s *session, id string) {
	v, err := a.config.Publish(r.Context(), id)
	result(w, map[string]uint64{"version": v}, err)
}

func filter(r *http.Request) (records.Filter, error) {
	q := r.URL.Query()
	from, e1 := strconv.ParseUint(q.Get("from"), 10, 64)
	to, e2 := strconv.ParseUint(q.Get("to"), 10, 64)
	page, size, err := pagination(r)
	if e1 != nil || e2 != nil || from >= to || err != nil {
		return records.Filter{}, records.ErrFilter
	}
	return records.Filter{From: from, To: to, Size: size, Page: page}, nil
}

func pagination(r *http.Request) (uint32, uint32, error) {
	q := r.URL.Query()
	size, err := strconv.ParseUint(q.Get("pageSize"), 10, 32)
	if err != nil || size < 1 || size > 1000 {
		return 0, 0, records.ErrFilter
	}
	// 请求省略页码时从第一页开始。页大小仍由调用方传入。
	page := uint64(1)
	if q.Has("page") {
		page, err = strconv.ParseUint(q.Get("page"), 10, 32)
		if err != nil || page == 0 {
			return 0, 0, records.ErrFilter
		}
	}
	return uint32(page), uint32(size), nil
}

func (a *API) history(w http.ResponseWriter, r *http.Request, _ *session, id string) {
	f, err := filter(r)
	f.Device = r.URL.Query().Get("deviceId")
	// 同一个 propertyId 参数可以在 URL 中出现多次，作为本次筛选的功能列表。
	f.Properties = r.URL.Query()["propertyId"]
	slices.Sort(f.Properties)
	if err != nil || f.Device == "" || slices.Contains(f.Properties, "") {
		result(w, nil, records.ErrFilter)
		return
	}
	// 采集历史保存在网关。把筛选条件交给网关查询，再将该页采样返回给浏览器。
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

func (a *API) eventPage(w http.ResponseWriter, r *http.Request, _ *session) {
	f, err := filter(r)
	if err != nil {
		result(w, nil, err)
		return
	}
	f.Type = r.URL.Query().Get("type")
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
	// 从已发布配置生成大屏订阅目录。按设备汇总各通信配置的功能，显示名优先用备注。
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
