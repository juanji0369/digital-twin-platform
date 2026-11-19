package httpapi

import (
	"net/http"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/monitoring"
)

const gatewayInstanceHeader = "X-Gateway-Instance"

type gatewayInfo struct {
	ID         string                `json:"gatewayId"`
	InstanceID string                `json:"instanceId"`
	Name       string                `json:"name"`
	Status     monitoring.StatusView `json:"status"`
}

func (a *API) gateways(w http.ResponseWriter, r *http.Request, _ *session) {
	items, err := a.config.Gateways(r.Context())
	if err != nil {
		result(w, nil, err)
		return
	}
	out := make([]gatewayInfo, 0, len(items))
	for _, item := range items {
		if view := a.gatewaysService.View(item.ID); view != nil && view.InstanceID() == item.InstanceID {
			out = append(out, gatewayInfo{
				ID: item.ID, InstanceID: item.InstanceID, Name: item.Name, Status: view.Status(),
			})
		}
	}
	respond(w, 200, out)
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

func (a *API) renameGateway(w http.ResponseWriter, r *http.Request, s *session) {
	var input struct {
		Name string `json:"name"`
	}
	if err := parse(w, r, 8192, &input); err != nil {
		respond(w, 400, "网关名称须为 1 至 100 字")
		return
	}
	item, err := a.config.RenameGateway(r.Context(), r.PathValue("gatewayId"), input.Name, s.username, r.Header.Get(gatewayInstanceHeader))
	result(w, map[string]string{"gatewayId": item.ID, "name": item.Name}, err)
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
