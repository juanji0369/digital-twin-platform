package drivers

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"

	"github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"
)

type opcSubscription struct {
	options model.OPCUAPointOptions
	cancel  context.CancelFunc
	done    chan struct{}
}

func sameMonitor(a, b model.OPCUAPointOptions) bool {
	return a.NodeID == b.NodeID && publishingInterval(a) == publishingInterval(b)
}

func publishingInterval(p model.OPCUAPointOptions) time.Duration {
	if p.PublishingInterval == 0 {
		return opcua.DefaultSubscriptionInterval
	}
	return ms(p.PublishingInterval)
}

func (d *opcuaDriver) reconcile(client *opcua.Client) {
	// live 按采集项 ID 跟踪订阅。每个订阅有自己的取消函数和完成通道。
	live := map[string]opcSubscription{}
	stop := func(s opcSubscription) { s.cancel(); <-s.done }
	defer func() {
		for _, s := range live {
			stop(s)
		}
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if client.State() == opcua.Closed {
			return
		}
		// 用最新配置生成目标订阅清单，主动轮询的采集项由调度器处理。
		target := map[string]collection.Point{}
		for _, p := range d.load() {
			target[p.PropertyID] = p
		}
		for id, s := range live {
			p, ok := target[id]
			// 删除或改变监控参数时等待旧订阅退出，后续再按新参数创建。
			if !ok || !sameMonitor(s.options, *p.Options.OPCUA) {
				stop(s)
				delete(live, id)
				continue
			}
			select {
			case <-s.done:
				// 移除已退出的订阅，连接就绪时可以重新创建。
				delete(live, id)
			default:
			}
		}
		if client.State() == opcua.Connected {
			for id, p := range target {
				if _, ok := live[id]; ok {
					continue
				}
				// 给每个新增订阅启动独立协程。连接或配置变化时可以单独取消并等待退出。
				ctx, cancel := context.WithCancel(d.ctx)
				done := make(chan struct{})
				live[id] = opcSubscription{*p.Options.OPCUA, cancel, done}
				go func() { defer close(done); d.subscribe(ctx, client, p) }()
			}
		}
		// 配置或连接变化会立即唤醒循环，定时检查也会发现已经退出的订阅。
		select {
		case <-d.ctx.Done():
			return
		case <-d.wake:
		case <-ticker.C:
		}
	}
}

func (d *opcuaDriver) subscribe(ctx context.Context, c *opcua.Client, p collection.Point) {
	o := *p.Options.OPCUA
	id, err := ua.ParseNodeID(o.NodeID)
	if err != nil {
		d.cb.Batch(ctx, []collection.Result{p.Result(model.Now(), 0, "DECODE_ERROR")})
		return
	}
	notify := make(chan *opcua.PublishNotificationData, 16)
	// 创建订阅和监控节点共享建立超时，后续收包由订阅上下文控制。
	setup, cancel := context.WithTimeout(ctx, ms(d.options.Timeout))
	defer cancel()
	sub, err := c.Subscribe(setup, &opcua.SubscriptionParameters{Interval: publishingInterval(o)}, notify)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("OPC UA 创建订阅失败", "node", o.NodeID, "error", err)
			d.cb.Batch(ctx, []collection.Result{p.Result(model.Now(), 0, "PROTOCOL_ERROR")})
		}
		return
	}
	// 退出时用独立的超时上下文撤销服务端订阅，避免沿用已经取消的收包上下文。
	defer func() {
		stop, done := context.WithTimeout(context.Background(), ms(d.options.Timeout))
		defer done()
		_ = sub.Cancel(stop)
	}()
	// 发布间隔控制服务端发送通知的节奏，节点采样间隔继承订阅发布间隔。
	request := opcua.NewMonitoredItemCreateRequestWithDefaults(id, ua.AttributeIDValue, 1)
	request.RequestedParameters.SamplingInterval = -1
	resp, err := sub.Monitor(setup, ua.TimestampsToReturnBoth, request)
	if err == nil {
		switch {
		case len(resp.Results) != 1:
			err = fmt.Errorf("监控结果数量为 %d", len(resp.Results))
		case resp.Results[0].StatusCode != ua.StatusOK:
			err = resp.Results[0].StatusCode
		}
	}
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("OPC UA 监控节点失败", "node", o.NodeID, "error", err)
			d.cb.Batch(ctx, []collection.Result{p.Result(model.Now(), 0, "PROTOCOL_ERROR")})
		}
		return
	}
	// 订阅建立后关闭建立阶段的计时器，持续收包使用订阅自己的上下文。
	cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case data := <-notify:
			if data == nil {
				return
			}
			if data.Error != nil {
				if ctx.Err() == nil {
					slog.Warn("OPC UA 订阅通知失败", "node", o.NodeID, "error", data.Error)
				}
				return
			}
			// 只处理数据变化通知，每个监控值都经统一质量检查后再交给运行时。
			message, ok := data.Value.(*ua.DataChangeNotification)
			if !ok {
				continue
			}
			at := model.Now()
			// 监控参数兼容时复用订阅，收到数据后按最新采集项配置生成采样。
			for _, latest := range d.load() {
				if latest.PropertyID != p.PropertyID || !sameMonitor(o, *latest.Options.OPCUA) {
					continue
				}
				batch := make([]collection.Result, 0, len(message.MonitoredItems))
				for _, v := range message.MonitoredItems {
					n, code := opcValue(o.NodeID, v.Value)
					batch = append(batch, latest.Result(at, n, code))
				}
				d.cb.Batch(ctx, batch)
				break
			}
		}
	}
}
