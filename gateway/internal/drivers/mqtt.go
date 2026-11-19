package drivers

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/ohler55/ojg/jp"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/settings"
)

type mqttDevice struct {
	pointSet
	ctx        context.Context
	cancel     context.CancelFunc
	cb         Callbacks
	client     mqtt.Client
	wake       chan struct{}
	connection chan struct{}
	wg         sync.WaitGroup
}

func MQTT(ctx context.Context, o model.ConnectionOptions, cb Callbacks) (Driver, error) {
	config, err := settings.ClientTLS(o.TLS.CA, o.TLS.Certificate, o.TLS.Key)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	d := &mqttDevice{ctx: ctx, cancel: cancel, cb: cb, wake: make(chan struct{}, 1), connection: make(chan struct{}, 1)}
	notify := func() {
		select {
		case d.connection <- struct{}{}:
		default:
		}
	}
	keep := ms(o.KeepaliveTimeMs)
	if keep == 0 {
		keep = 10 * time.Second
	}
	opts := mqtt.NewClientOptions().AddBroker(o.Broker).SetClientID(o.ClientID).SetUsername(o.Username).
		SetPassword(o.Password).SetConnectTimeout(ms(o.Timeout)).SetWriteTimeout(ms(o.Timeout)).
		SetTLSConfig(config).SetKeepAlive(keep).SetAutoReconnect(true).
		SetMaxReconnectInterval(4 * time.Second).SetCleanSession(true).
		SetOnConnectHandler(func(mqtt.Client) { notify() }).
		SetConnectionLostHandler(func(mqtt.Client, error) { notify() }).
		SetDefaultPublishHandler(d.consume)
	d.client = mqtt.NewClient(opts)
	d.wg.Go(d.run)
	return d, nil
}

func (d *mqttDevice) signal() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}
func (d *mqttDevice) Update(points []Point)                         { d.pointSet.Update(points); d.signal() }
func (d *mqttDevice) Poll(context.Context, Point) (float64, string) { return 0, "PROTOCOL_ERROR" }
func (d *mqttDevice) Close()                                        { d.cancel(); d.client.Disconnect(250); d.wg.Wait() }

func (d *mqttDevice) run() {
	for d.ctx.Err() == nil {
		token := d.client.Connect()
		select {
		case <-d.ctx.Done():
			return
		case <-token.Done():
		}
		if token.Error() == nil {
			break
		}
		d.cb.State("CONNECTION_ERROR")
		if !wait(d.ctx, time.Second) {
			return
		}
	}
	current := map[string]byte{}
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-d.wake:
		case <-d.connection:
			clear(current)
		case <-timer.C:
		}
		if !d.client.IsConnectionOpen() {
			clear(current)
			d.cb.State("CONNECTION_ERROR")
			continue
		}
		topics := map[string]byte{}
		for _, p := range d.load() {
			t := p.Options.Topic
			if qos, ok := topics[t]; !ok || p.Options.QOS > qos {
				topics[t] = p.Options.QOS
			}
		}
		for topic := range current {
			if _, exists := topics[topic]; !exists {
				if d.await(d.client.Unsubscribe(topic)) {
					delete(current, topic)
				}
			}
		}
		updates := map[string]byte{}
		for topic, qos := range topics {
			if before, exists := current[topic]; !exists || before != qos {
				updates[topic] = qos
			}
		}
		if len(updates) > 0 {
			token := d.client.SubscribeMultiple(updates, nil)
			if response, ok := token.(*mqtt.SubscribeToken); ok && d.await(response) {
				// SUBACK 可逐主题拒绝，令牌完成只表示收到应答。
				grants := response.Result()
				for topic, requested := range updates {
					if granted, exists := grants[topic]; exists && granted <= requested {
						current[topic] = requested
					}
				}
			}
		}
		if d.ctx.Err() != nil {
			return
		}
		switch {
		case !d.client.IsConnectionOpen():
			d.cb.State("CONNECTION_ERROR")
		case !maps.Equal(current, topics):
			d.cb.State("SUBSCRIPTION_ERROR")
		default:
			d.cb.State("OK")
		}
	}
}

func (d *mqttDevice) await(t mqtt.Token) bool {
	select {
	case <-d.ctx.Done():
		return false
	case <-t.Done():
		return t.Error() == nil
	}
}

func (d *mqttDevice) consume(_ mqtt.Client, message mqtt.Message) {
	if d.ctx.Err() != nil {
		return
	}
	at := model.Now()
	var output []Result
	for _, p := range d.load() {
		if !matchTopic(p.Options.Topic, message.Topic()) {
			continue
		}
		var value float64
		var code string
		if p.Options.PayloadType == "json" {
			value, code = jsonField(message.Payload(), p.Options.ValuePath)
		} else {
			value, code = p.Field(message.Payload())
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
	if len(results) != 1 {
		return 0, "DECODE_ERROR"
	}
	if n, ok := number(results[0]); ok {
		return n, ""
	}
	return 0, "DECODE_ERROR"
}

func matchTopic(filter, topic string) bool {
	if strings.HasPrefix(topic, "$") && !strings.HasPrefix(filter, "$") {
		return false
	}
	if strings.HasPrefix(filter, "$share/") {
		parts := strings.SplitN(filter, "/", 3)
		if len(parts) != 3 {
			return false
		}
		filter = parts[2]
	}
	target, pattern := strings.Split(topic, "/"), strings.Split(filter, "/")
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
