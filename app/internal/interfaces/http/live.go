package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/monitoring"
)

type envelope struct {
	Type           string `json:"type"`
	SubscriptionID string `json:"subscriptionId"`
	GatewayID      string `json:"gatewayId"`
	Data           any    `json:"data"`
}

type liveSubscription struct {
	gateway string
	view    *monitoring.Gateway
	sub     *monitoring.Subscription
	cancel  context.CancelFunc
}
type liveChange struct {
	id           string
	subscription *monitoring.Subscription
}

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
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(8192)
	ctx, cancel := context.WithDeadline(r.Context(), s.expires)
	defer cancel()
	go func() {
		select {
		case <-s.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	in := make(chan envelope)
	go func() {
		defer cancel()
		for {
			var m envelope
			if wsjson.Read(ctx, ws, &m) != nil {
				return
			}
			select {
			case in <- m:
			case <-ctx.Done():
				return
			}
		}
	}()
	subs := map[string]liveSubscription{}
	subscribed := map[string]struct{}{}
	changes := make(chan liveChange)
	defer func() {
		for _, p := range subs {
			p.cancel()
			p.view.Unsubscribe(p.sub)
		}
	}()
	send := func(m envelope) bool {
		c, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		return wsjson.Write(c, ws, m) == nil
	}
	fail := func(m envelope, code int, message string) bool {
		m.Type = "error"
		m.Data = map[string]any{"code": code, "message": message}
		return send(m)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case update := <-changes:
			p, ok := subs[update.id]
			if !ok || p.sub != update.subscription {
				continue
			}
			messages, closed := p.sub.Drain()
			if closed {
				_ = ws.Close(websocket.StatusPolicyViolation, "订阅消费溢出")
				return
			}
			for _, u := range messages {
				if u.Type == "gatewayRemoved" {
					p.cancel()
					delete(subs, update.id)
					delete(subscribed, p.gateway)
					if !fail(envelope{SubscriptionID: update.id, GatewayID: p.gateway}, 404, "网关已删除") {
						return
					}
					break
				}
				if !send(envelope{u.Type, update.id, p.gateway, u.Data}) {
					return
				}
			}
		case m := <-in:
			id := m.SubscriptionID
			if id == "" || (m.Type != "subscribe" && m.Type != "unsubscribe") {
				if !fail(m, 400, "订阅消息非法") {
					return
				}
				continue
			}
			if m.Type == "unsubscribe" {
				if p, ok := subs[id]; ok && p.gateway == m.GatewayID {
					p.cancel()
					p.view.Unsubscribe(p.sub)
					delete(subs, id)
					delete(subscribed, m.GatewayID)
				} else {
					if !fail(m, 400, "订阅不存在") {
						return
					}
					continue
				}
				m.Type = "unsubscribed"
				m.Data = struct{}{}
				if !send(m) {
					return
				}
				continue
			}
			view := a.rpc.View(m.GatewayID)
			if view == nil {
				if !fail(m, 404, "网关不存在") {
					return
				}
				continue
			}
			_, duplicateID := subs[id]
			_, duplicateGateway := subscribed[m.GatewayID]
			if duplicateID || duplicateGateway {
				if !fail(m, 409, "订阅标识或订阅网关重复") {
					return
				}
				continue
			}
			sub, snapshot := view.Subscribe()
			if sub == nil {
				if !fail(m, 404, "网关不存在") {
					return
				}
				continue
			}
			child, stop := context.WithCancel(ctx)
			subs[id] = liveSubscription{m.GatewayID, view, sub, stop}
			subscribed[m.GatewayID] = struct{}{}
			m.Type = "snapshot"
			m.Data = snapshot
			if !send(m) {
				return
			}
			go func() {
				for {
					select {
					case <-child.Done():
						return
					case <-sub.Ready():
						select {
						case changes <- liveChange{id, sub}:
						case <-child.Done():
							return
						}
					}
				}
			}()
		}
	}
}
