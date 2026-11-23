package httpapi

import (
	"net/http"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type auditResponse struct {
	http.ResponseWriter
	record func(int)
}

func (w *auditResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *auditResponse) WriteHeader(code int) {
	if w.record != nil && (code >= 200 || code == http.StatusSwitchingProtocols) {
		w.record(code)
		w.record = nil
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *auditResponse) Write(data []byte) (int, error) {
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
		out := &auditResponse{ResponseWriter: w, record: func(status int) {
			a.events.Publish("api.resp", gateway, map[string]any{"requestId": id, "statusCode": status})
		}}
		next(out, r)
		if out.record != nil {
			out.WriteHeader(http.StatusOK)
		}
	}
}
