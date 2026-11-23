package httpapi

import (
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
	"net/http"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/monitoring"
)

const gatewayInstanceHeader = "X-Gateway-Instance"

func (a *API) gateways(w http.ResponseWriter, r *http.Request, _ *session) {
	page, size, err := pagination(r)
	if err != nil {
		result(w, nil, err)
		return
	}
	rows := a.gatewaysService.Dashboard.List(r.URL.Query().Get("keyword"))
	total := uint64(len(rows))
	start := min(uint64(page-1)*uint64(size), total)
	end := min(start+uint64(size), total)
	respond(w, 200, records.Page[monitoring.SummaryRow]{Data: rows[start:end], Page: page, Size: size, Total: total})
}

func (a *API) createGateway(w http.ResponseWriter, r *http.Request, s *session) {
	var input struct {
		ID   string `json:"gatewayId"`
		Name string `json:"name"`
	}
	if err := parse(w, r, 8192, &input); err != nil {
		respond(w, 400, "网关参数非法")
		return
	}
	item, token, err := a.config.CreateGateway(r.Context(), input.ID, input.Name, s.username)
	result(w, map[string]string{"gatewayId": item.ID, "name": item.Name, "token": token}, err)
}

func (a *API) rotateGateway(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("gatewayId")
	token, err := a.config.RotateGateway(r.Context(), id, s.username, r.Header.Get(gatewayInstanceHeader))
	result(w, map[string]string{"gatewayId": id, "token": token}, err)
}

func (a *API) deleteGateway(w http.ResponseWriter, r *http.Request, s *session) {
	err := a.config.DeleteGateway(r.Context(), r.PathValue("gatewayId"), s.username, r.Header.Get(gatewayInstanceHeader))
	result(w, struct{}{}, err)
}
