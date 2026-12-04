package drivers

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/juanji0369/digital-twin-platform/gateway/internal/collection"
	"github.com/juanji0369/digital-twin-platform/internal/model"
	"github.com/juanji0369/digital-twin-platform/internal/settings"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/ohler55/ojg/jp"
)

type mqttDriver struct {
	pointSet
	ctx        context.Context
	cancel     context.CancelFunc
	cb         Callbacks
	client     mqtt.Client
	options    *mqtt.ClientOptions
	timeout    atomic.Uint32
	wake       chan struct{}
	connection chan struct{}
	wg         sync.WaitGroup
	// 被拒绝的主题即使与已授权的通配订阅重叠，也不能产生成功样本。
	rejectedMu sync.RWMutex
	rejected   map[string]bool
}

func MQTT(ctx context.Context, options model.ConnectionOptions, points []collection.Point, cb Callbacks) (Driver, error) {
	o := options.MQTT
	config, err := settings.ClientTLS(o.TLS.CA, o.TLS.Certificate, o.TLS.Key)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	d := &mqttDriver{ctx: ctx, cancel: cancel, cb: cb, wake: make(chan struct{}, 1), connection: make(chan struct{}, 1)}
	// 连接回调只发送一个非阻塞提醒，后台循环醒来后查看客户端的最新连接状态。
	notify := func() {
		select {
		case d.connection <- struct{}{}:
		default:
		}
	}
	// 连接建立后由 MQTT 客户端自动重连。每次会话从空订阅开始，因此网关需要重新订阅。
	opts := mqtt.NewClientOptions().AddBroker(o.Broker).SetClientID(o.ClientID).SetUsername(o.Username).
		SetPassword(o.Password).SetConnectTimeout(ms(o.Timeout)).SetWriteTimeout(ms(o.Timeout)).
		SetTLSConfig(config).SetKeepAlive(o.Keepalive()).SetAutoReconnect(true).
		SetMaxReconnectInterval(4 * time.Second).SetCleanSession(true).
		SetOnConnectHandler(func(mqtt.Client) { notify() }).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) {
			slog.Warn("MQTT 连接中断", "clientId", o.ClientID, "error", err)
			notify()
		}).
		SetDefaultPublishHandler(d.consume)
	d.UpdateConnection(options)
	opts.SetReconnectingHandler(func(_ mqtt.Client, opts *mqtt.ClientOptions) { opts.SetConnectTimeout(ms(d.timeout.Load())) })
	d.options = opts
	d.pointSet.Update(points)
	d.wg.Go(d.run)
	return d, nil
}

func (d *mqttDriver) signal() {
	// 更新采集项时唤醒订阅循环。已有待处理唤醒时合并信号，循环醒来后读取最新采集项。
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

func (d *mqttDriver) Update(points []collection.Point) {
	// 先发布新的采集项，再提醒后台重新计算主题和 QoS。
	d.pointSet.Update(points)
	d.signal()
}

func (d *mqttDriver) Close() {
	// 通知重试和订阅循环退出，再断开 MQTT 会话并等待驱动协程结束。
	d.cancel()
	d.wg.Wait()
}

func (d *mqttDriver) run() {
	defer func() {
		if d.client != nil {
			d.client.Disconnect(250)
		}
	}()
	// 首次连接失败由网关按秒重试。等待连接结果时也监听驱动关闭。
	for d.ctx.Err() == nil {
		d.options.SetConnectTimeout(ms(d.timeout.Load()))
		d.client = mqtt.NewClient(d.options)
		token := d.client.Connect()
		select {
		case <-d.ctx.Done():
			return
		case <-token.Done():
		}
		if token.Error() == nil {
			break
		}
		if conn, ok := token.(*mqtt.ConnectToken); ok {
			slog.Warn("MQTT 建连失败", "error", token.Error(), "returnCode", conn.ReturnCode())
		} else {
			slog.Warn("MQTT 建连失败", "error", token.Error())
		}
		d.cb.State("CONNECTION_ERROR")
		if !wait(d.ctx, time.Second) {
			return
		}
	}
	// current 保存已确认的订阅和请求的 QoS。连接变化、配置更新或定时检查都可触发对照。
	current := map[string]byte{}
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-d.wake:
		case <-d.connection:
			// 连接状态变化清空已订阅记录，重连后按当前采集项重新订阅。
			clear(current)
		case <-timer.C:
		}
		if !d.client.IsConnectionOpen() {
			clear(current)
			d.cb.State("CONNECTION_ERROR")
			continue
		}
		d.cb.State("OK")
		// 同一主题由多个采集项使用时，按其中最高的 QoS 订阅。
		topics := map[string]byte{}
		points := d.load()
		for _, p := range points {
			t := p.Options.MQTT.Topic
			if qos, ok := topics[t]; !ok || p.Options.MQTT.QOS > qos {
				topics[t] = p.Options.MQTT.QOS
			}
		}
		// 逐项撤销已删除的主题，只有 Broker 确认后才从本地订阅表移除。
		for topic := range current {
			if _, exists := topics[topic]; !exists {
				if d.await(d.client.Unsubscribe(topic)) {
					delete(current, topic)
				}
			}
		}
		// 只向 Broker 请求新增的主题和 QoS 有变化的主题。
		updates := map[string]byte{}
		for topic, qos := range topics {
			if before, exists := current[topic]; !exists || before != qos {
				updates[topic] = qos
			}
		}
		if len(updates) > 0 {
			d.subscribe(updates, current, points)
		}
	}
}

func (d *mqttDriver) subscribe(updates, current map[string]byte, points []collection.Point) {
	token := d.client.SubscribeMultiple(updates, nil)
	select {
	case <-d.ctx.Done():
		return
	case <-token.Done():
	}
	if !d.client.IsConnectionOpen() {
		clear(current)
		d.cb.State("CONNECTION_ERROR")
		return
	}
	var grants map[string]byte
	if err := token.Error(); err != nil {
		slog.Warn("MQTT 订阅失败", "error", err)
	} else if response, ok := token.(*mqtt.SubscribeToken); ok {
		grants = response.Result()
	}
	// SUBACK 逐主题返回结果。被拒绝的主题只影响引用它的功能，下一轮继续重试。
	failed := make(map[string]bool)
	for topic, qos := range updates {
		if grant, ok := grants[topic]; ok && grant <= 2 {
			current[topic] = qos
		} else {
			delete(current, topic)
			failed[topic] = true
			if grant, ok := grants[topic]; ok {
				slog.Warn("MQTT 主题订阅失败", "topic", topic, "suback", grant)
			}
		}
	}
	d.rejectedMu.Lock()
	d.rejected = failed
	d.rejectedMu.Unlock()
	at := model.Now()
	var results []collection.Result
	for _, p := range points {
		if failed[p.Options.MQTT.Topic] {
			results = append(results, p.Result(at, 0, "SUBSCRIPTION_ERROR"))
		}
	}
	if len(results) > 0 {
		d.cb.Batch(d.ctx, results)
	}
}

func (d *mqttDriver) await(t mqtt.Token) bool {
	// 同时等 Broker 操作结束和驱动取消，让停机可退出等待。
	select {
	case <-d.ctx.Done():
		return false
	case <-t.Done():
		return t.Error() == nil
	}
}

func (d *mqttDriver) consume(_ mqtt.Client, message mqtt.Message) {
	if d.ctx.Err() != nil {
		return
	}
	at := model.Now()
	var output []collection.Result
	// 同一消息可以匹配多个采集项。每项按配置取 JSON 字段或原始字节，最后用同一采样时间批量交付。
	d.rejectedMu.RLock()
	rejected := d.rejected
	d.rejectedMu.RUnlock()
	for _, p := range d.load() {
		if rejected[p.Options.MQTT.Topic] || !matchTopic(p.Options.MQTT.Topic, message.Topic()) {
			continue
		}
		var value float64
		var code string
		if p.Options.MQTT.PayloadType == "json" {
			value, code = jsonField(message.Payload(), p.Options.MQTT.ValuePath)
		} else {
			value, code = field(p, message.Payload())
		}
		output = append(output, p.Result(at, value, code))
	}
	d.cb.Batch(d.ctx, output)
}

func jsonField(payload []byte, path string) (float64, string) {
	var value any
	if json.Unmarshal(payload, &value) != nil {
		return 0, "DECODE_ERROR"
	}
	expr, err := jp.ParseString(path)
	if err != nil {
		return 0, "DECODE_ERROR"
	}
	results := expr.Get(value)
	// 一个采集项需要唯一数值，JSONPath 匹配不到或命中多项均视为解码失败。
	if len(results) != 1 {
		return 0, "DECODE_ERROR"
	}
	if n, ok := number(results[0]); ok {
		return n, ""
	}
	return 0, "DECODE_ERROR"
}

func matchTopic(filter, topic string) bool {
	// MQTT 的系统主题以 $ 开头，普通通配符过滤器匹配不到这类主题。
	if strings.HasPrefix(topic, "$") && !strings.HasPrefix(filter, "$") {
		return false
	}
	// 共享订阅前缀和组名只用于 Broker 分发，匹配实际消息前先剥离这两段。
	if strings.HasPrefix(filter, "$share/") {
		parts := strings.SplitN(filter, "/", 3)
		if len(parts) != 3 {
			return false
		}
		filter = parts[2]
	}
	target, pattern := strings.Split(topic, "/"), strings.Split(filter, "/")
	// # 可匹配剩余层级，+ 只匹配当前一层，其余层级必须精确匹配。
	for i, p := range pattern {
		if p == "#" {
			return true
		}
		if i >= len(target) || p != "+" && p != target[i] {
			return false
		}
	}
	return len(target) == len(pattern)
}

func (d *mqttDriver) UpdateConnection(o model.ConnectionOptions) { d.timeout.Store(o.MQTT.Timeout) }
