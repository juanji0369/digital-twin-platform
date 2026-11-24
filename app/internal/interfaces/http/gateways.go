package httpapi

import (
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
	"net/http"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/gatewayview"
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
	// 对排序后的结果计算分页区间，页码超过末尾时返回空页。
	start := min(uint64(page-1)*uint64(size), total)
	end := min(start+uint64(size), total)
	respond(w, 200, records.Page[gatewayview.SummaryRow]{Data: rows[start:end], Page: page, Size: size, Total: total})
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
	item, err := a.config.CreateGateway(r.Context(), input.ID, input.Name)
	result(w, map[string]string{"gatewayId": item.ID, "name": item.Name, "token": item.Token}, err)
}

func (a *API) rotateGateway(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("gatewayId")
	// 把前端看到的网关实例标识一并交给配置服务，避免刷新前操作已重新登记的同 ID 网关。
	token, err := a.config.RotateGateway(r.Context(), id, r.Header.Get(gatewayInstanceHeader))
	result(w, map[string]string{"gatewayId": id, "token": token}, err)
}

func (a *API) deleteGateway(w http.ResponseWriter, r *http.Request, s *session) {
	err := a.config.DeleteGateway(r.Context(), r.PathValue("gatewayId"), r.Header.Get(gatewayInstanceHeader))
	result(w, struct{}{}, err)
}
