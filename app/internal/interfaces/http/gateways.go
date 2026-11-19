package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	conf "github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/infrastructure"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

var gatewayIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

type gatewayInfo struct {
	ID     string                `json:"gatewayId"`
	Name   string                `json:"name"`
	Status monitoring.StatusView `json:"status"`
}

func (a *API) gateways(w http.ResponseWriter, r *http.Request, _ *session) {
	items, err := a.repo.Registrations(r.Context())
	if err != nil {
		result(w, nil, err)
		return
	}
	out := make([]gatewayInfo, 0, len(items))
	for _, item := range items {
		if view := a.rpc.View(item.ID); view != nil {
			out = append(out, gatewayInfo{item.ID, item.Name, view.Status()})
		}
	}
	respond(w, 200, out)
}

func gatewayToken() (string, [sha256.Size]byte) {
	var raw [32]byte
	rand.Read(raw[:])
	token := hex.EncodeToString(raw[:])
	return token, sha256.Sum256([]byte(token))
}

func validName(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= 100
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
	input.Name = strings.TrimSpace(input.Name)
	if !gatewayIDPattern.MatchString(input.ID) || !validName(input.Name) {
		respond(w, 400, "网关 ID 须为 1 至 64 个字母、数字、下划线或连字符，且以字母或数字开头。名称须为 1 至 100 字。")
		return
	}
	token, digest := gatewayToken()
	a.gatewayWrites.Lock()
	err := a.repo.Register(r.Context(), conf.Registration{ID: input.ID, Name: input.Name, Digest: digest[:]})
	if err == nil {
		empty := domain.View{Config: model.Configuration{GatewayID: input.ID, ReportInterval: 1000, Devices: []model.Device{}}}
		a.rpc.Register(input.ID, monitoring.New(input.ID, empty), digest)
	}
	a.gatewayWrites.Unlock()
	if err != nil {
		result(w, nil, err)
		return
	}
	a.log(input.ID, "gateway.created", s.username, 0, nil)
	respond(w, 200, map[string]string{"gatewayId": input.ID, "name": input.Name, "token": token})
}

func (a *API) renameGateway(w http.ResponseWriter, r *http.Request, s *session) {
	var input struct {
		Name string `json:"name"`
	}
	if err := parse(w, r, 8192, &input); err != nil || !validName(strings.TrimSpace(input.Name)) {
		respond(w, 400, "网关名称须为 1 至 100 字")
		return
	}
	id, name := r.PathValue("gatewayId"), strings.TrimSpace(input.Name)
	a.gatewayWrites.Lock()
	err := a.repo.UpdateRegistration(r.Context(), id, name, nil)
	var version uint64
	if err == nil {
		version = a.rpc.View(id).Status().Version
	}
	a.gatewayWrites.Unlock()
	if err == nil {
		a.log(id, "gateway.renamed", s.username, version, nil)
	}
	result(w, map[string]string{"gatewayId": id, "name": name}, err)
}

func (a *API) rotateGateway(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("gatewayId")
	token, digest := gatewayToken()
	a.gatewayWrites.Lock()
	err := a.repo.UpdateRegistration(r.Context(), id, "", digest[:])
	var version uint64
	if err == nil {
		a.rpc.Rotate(id, digest)
		version = a.rpc.View(id).Status().Version
	}
	a.gatewayWrites.Unlock()
	if err == nil {
		a.log(id, "gateway.token.rotated", s.username, version, nil)
	}
	result(w, map[string]string{"gatewayId": id, "token": token}, err)
}

func (a *API) deleteGateway(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("gatewayId")
	a.gatewayWrites.Lock()
	var version uint64
	if view := a.rpc.View(id); view != nil {
		version = view.Status().Version
	}
	err := a.repo.DeleteRegistration(r.Context(), id)
	if err == nil {
		a.rpc.Remove(id)
	}
	a.gatewayWrites.Unlock()
	if err == nil {
		a.log(id, "gateway.deleted", s.username, version, nil)
	}
	result(w, struct{}{}, err)
}
