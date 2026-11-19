package httpapi

import (
	"net/http"

	websocketapi "github.com/yuzhiyi520/digital-twin-platform/app/internal/interfaces/websocket"
)

func (a *API) websocket(w http.ResponseWriter, r *http.Request) {
	s := a.current(r)
	if s == nil {
		respond(w, 401, "请先登录")
		return
	}
	if !sameOrigin(r) {
		respond(w, 403, "来源不受信任")
		return
	}
	websocketapi.Serve(w, r, s.expires, s.done, a.gatewaysService.View)
}
