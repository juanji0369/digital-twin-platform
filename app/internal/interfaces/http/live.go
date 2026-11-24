package httpapi

import (
	"context"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/gatewayview"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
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
	id := model.ID()
	var closeCode *int
	trace := func(kind, gateway string, details map[string]any) {
		details["connectionId"] = id
		a.events.Publish("ws."+kind, gateway, details)
	}
	trace("connect", "", map[string]any{})
	defer func() { trace("disconnect", "", map[string]any{"closeCode": closeCode}) }()
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)
	hub := a.gatewaysService.Dashboard
	b := hub.Connect()
	defer hub.Disconnect(b)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// 单独读取浏览器发来的订阅变更，主循环可同时把网关状态和采样写回这条连接。
	reader := make(chan error, 1)
	go func() {
		for {
			var m struct {
				Type string
				Data []gatewayview.SubscriptionGroup
			}
			if err := wsjson.Read(ctx, conn, &m); err != nil {
				reader <- err
				return
			}
			// 每条订阅消息给出完整列表。消息类型或订阅内容有误时结束这条连接。
			if m.Type != "setSampleSubscriptions" || m.Data == nil || !hub.Subscribe(b, m.Data) {
				reader <- websocket.CloseError{Code: websocket.StatusPolicyViolation, Reason: "采集订阅非法"}
				return
			}
			trace("setSampleSubscriptions", "", map[string]any{"subscriptions": m.Data})
		}
	}()
	for {
		select {
		case err := <-reader:
			code := websocket.CloseStatus(err)
			if code < 0 {
				trace("error", "", map[string]any{"message": err.Error()})
			} else {
				n := int(code)
				closeCode = &n
				if code == websocket.StatusPolicyViolation {
					conn.Close(code, "采集订阅非法")
				}
			}
			return
		case <-ctx.Done():
			return
		case m, ok := <-b.Queue:
			if !ok {
				return
			}
			// 对单次 WebSocket 写入设超时，避免浏览器停止接收后长期占住连接。
			send, stop := context.WithTimeout(ctx, 5*time.Second)
			err := wsjson.Write(send, conn, m)
			stop()
			if err != nil {
				trace("error", m.Gateway, map[string]any{"message": err.Error()})
				return
			}
			// 审计记录上报时间和样本条数，具体采样内容留在实时推送消息中。
			details := map[string]any{}
			if batch, ok := m.Data.(gatewayview.SampleReport); ok {
				details["timestamp"] = batch.Timestamp
				details["sampleCount"] = len(batch.Samples)
			}
			trace(m.Type, m.Gateway, details)
		}
	}
}
