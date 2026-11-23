package httpapi

import (
	"context"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/monitoring"
	"net/http"
	"time"
)

func (a *API) websocket(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		respond(w, 403, "来源不受信任")
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)
	hub := a.gatewaysService.Dashboard
	b := hub.Connect()
	defer hub.Disconnect(b)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		defer cancel()
		for {
			var m struct {
				Type string
				Data []monitoring.SubscriptionGroup
			}
			if wsjson.Read(ctx, conn, &m) != nil {
				return
			}
			if m.Type != "setSampleSubscriptions" || m.Data == nil || !hub.Subscribe(b, m.Data) {
				conn.Close(websocket.StatusPolicyViolation, "采集订阅非法")
				return
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case m, ok := <-b.Queue:
			if !ok {
				return
			}
			send, stop := context.WithTimeout(ctx, 5*time.Second)
			err := wsjson.Write(send, conn, m)
			stop()
			if err != nil {
				return
			}
		}
	}
}
