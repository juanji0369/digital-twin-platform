package httpapi

import (
	"net/http"

	"github.com/juanji0369/digital-twin-platform/internal/model"
)

type auditResponse struct {
	http.ResponseWriter
	record func(int)
}

func (w *auditResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *auditResponse) WriteHeader(code int) {
	// 只在最终状态码或 WebSocket 握手成功时记录响应。清空回调，后续写正文时就不会重复记录。
	if w.record != nil && (code >= 200 || code == http.StatusSwitchingProtocols) {
		w.record(code)
		w.record = nil
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *auditResponse) Write(data []byte) (int, error) {
	// 直接写正文时 HTTP 会隐式返回 200。先经过包装层写状态码，才能记录对应的审计事件。
	if w.record != nil {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}

func (a *API) auditHTTP(next http.HandlerFunc) http.HandlerFunc {
	if a.events == nil {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		id := model.ID()
		gateway := r.PathValue("gatewayId")
		a.events.Publish("api.req", gateway, map[string]string{
			"requestId": id, "method": r.Method, "path": r.URL.EscapedPath(),
		})
		// 请求和响应沿用同一 requestId，草稿保存和丢弃也通过这对事件追踪。
		out := &auditResponse{ResponseWriter: w, record: func(status int) {
			a.events.Publish("api.resp", gateway, map[string]any{"requestId": id, "statusCode": status})
		}}
		next(out, r)
		if out.record != nil {
			out.WriteHeader(http.StatusOK)
		}
	}
}
