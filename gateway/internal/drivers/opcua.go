package drivers

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type opcDevice struct {
	pointSet
	ctx     context.Context
	cancel  context.CancelFunc
	cb      Callbacks
	options model.OPCUAConnectionOptions
	client  atomic.Pointer[opcua.Client]
	wake    chan struct{}
	wg      sync.WaitGroup
}

func OPCUA(ctx context.Context, o model.ConnectionOptions, cb Callbacks) (Driver, error) {
	ctx, cancel := context.WithCancel(ctx)
	d := &opcDevice{ctx: ctx, cancel: cancel, cb: cb, options: *o.OPCUA, wake: make(chan struct{}, 1)}
	// 后台协程负责建立会话和维护订阅。主动轮询在调度器的任务中执行。
	d.wg.Go(d.run)
	return d, nil
}

func (d *opcDevice) signal() {
	// 使用容量为一的通道合并唤醒，后台循环按最新状态检查订阅。
	select {
	case d.wake <- struct{}{}:
	default:
	}
}
func (d *opcDevice) Update(points []Point) {
	// 先替换采集配置，再唤醒后台增删订阅。
	d.pointSet.Update(points)
	d.signal()
}
func (d *opcDevice) Close() {
	// 通知连接循环和各订阅退出，等会话清理完成后再返回。
	d.cancel()
	d.wg.Wait()
}

func (d *opcDevice) PollRequest(ctx context.Context, _ model.RequestOptions, points []Point) {
	nodes := make([]*ua.ReadValueID, 0, len(points))
	positions := make([]int, 0, len(points))
	codes := make([]string, len(points))
	values := make([]float64, len(points))
	for i, p := range points {
		id, err := ua.ParseNodeID(p.Options.OPCUA.NodeID)
		if err != nil {
			codes[i] = "DECODE_ERROR"
			continue
		}
		nodes = append(nodes, &ua.ReadValueID{NodeID: id, AttributeID: ua.AttributeIDValue})
		positions = append(positions, i)
	}
	if len(nodes) > 0 {
		results, code := d.readNodes(ctx, nodes)
		for j, i := range positions {
			codes[i] = code
			if code == "" {
				values[i], codes[i] = opcValue(points[i].Options.OPCUA.NodeID, results[j])
			}
		}
	}
	if ctx.Err() != nil {
		return
	}
	at := model.Now()
	batch := make([]Result, len(points))
	for i, p := range points {
		batch[i] = p.Result(at, values[i], codes[i])
	}
	d.cb.Batch(ctx, batch)
}
func (d *opcDevice) readNodes(ctx context.Context, nodes []*ua.ReadValueID) ([]*ua.DataValue, string) {
	c := d.client.Load()
	if c == nil || c.State() != opcua.Connected {
		return nil, "CONNECTION_ERROR"
	}
	ctx, cancel := context.WithTimeout(ctx, ms(d.options.Timeout))
	defer cancel()
	resp, err := c.Read(ctx, &ua.ReadRequest{TimestampsToReturn: ua.TimestampsToReturnBoth, NodesToRead: nodes})
	if err != nil {
		slog.Warn("OPC UA 读取失败", "endpoint", d.options.Endpoint, "error", err)
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ua.StatusBadTimeout) {
			return nil, "TIMEOUT"
		}
		if c.State() != opcua.Connected {
			return nil, "CONNECTION_ERROR"
		}
		return nil, "PROTOCOL_ERROR"
	}
	if resp == nil || len(resp.Results) != len(nodes) {
		return nil, "PROTOCOL_ERROR"
	}
	return resp.Results, ""
}

func opcValue(node string, value *ua.DataValue) (float64, string) {
	// 只接收 Good 质量，Uncertain 和 Bad 都以质量异常上报。
	if value == nil {
		return 0, "PROTOCOL_QUALITY_BAD"
	}
	if uint32(value.Status)&0xc0000000 != 0 {
		slog.Warn("OPC UA 节点质量异常", "node", node, "statusCode", uint32(value.Status), "status", value.Status.Error())
		return 0, "PROTOCOL_QUALITY_BAD"
	}
	if value.Value == nil {
		return 0, "DECODE_ERROR"
	}
	// 解开 OPC UA 数据值。布尔量映射为 0 或 1，数值类型统一转成 float64。
	data := value.Value.Value()
	if boolean, ok := data.(bool); ok {
		if boolean {
			return 1, ""
		}
		return 0, ""
	}
	if n, ok := number(data); ok {
		return n, ""
	}
	return 0, "DECODE_ERROR"
}

func (d *opcDevice) connect() (client *opcua.Client, err error) {
	o := d.options
	ctx, cancel := context.WithTimeout(d.ctx, ms(o.Timeout))
	defer cancel()
	mode := ua.MessageSecurityModeNone
	switch strings.ToLower(o.SecurityMode) {
	case "sign":
		mode = ua.MessageSecurityModeSign
	case "signandencrypt":
		mode = ua.MessageSecurityModeSignAndEncrypt
	}
	policy := o.SecurityPolicy
	if policy == "" {
		policy = ua.SecurityPolicyURINone
	}
	// 先向服务器获取端点清单。连接选项需要与服务端支持的安全策略和认证方式匹配。
	endpoints, err := opcua.GetEndpoints(ctx, o.Endpoint, opcua.DialTimeout(ms(o.Timeout)), opcua.RequestTimeout(ms(o.Timeout)))
	if err != nil {
		return nil, err
	}
	token := ua.UserTokenTypeAnonymous
	opts := []opcua.Option{opcua.AutoReconnect(true), opcua.DialTimeout(ms(o.Timeout)), opcua.RequestTimeout(ms(o.Timeout)),
		opcua.SessionTimeout(ms(o.SessionTimeout)), opcua.StateChangedFunc(func(state opcua.ConnState) {
			if d.ctx.Err() != nil {
				return
			}
			// 连接状态变化时更新运行状态，同时唤醒订阅管理循环重新检查。
			switch state {
			case opcua.Connected:
				d.cb.State("OK")
				d.signal()
			case opcua.Disconnected, opcua.Reconnecting, opcua.Closed:
				d.cb.State("CONNECTION_ERROR")
				d.signal()
			}
		})}
	// 会话用户认证支持用户名密码、证书或匿名。它和下面用于保护通道的证书配置各有用途。
	switch o.Auth.Type {
	case "username":
		token = ua.UserTokenTypeUserName
		opts = append(opts, opcua.AuthUsername(o.Auth.Username, o.Auth.Password))
	case "certificate":
		token = ua.UserTokenTypeCertificate
		cert, err := readCertificate(o.Auth.Certificate)
		if err != nil {
			return nil, err
		}
		key, err := readRSAKey(o.Auth.Key)
		if err != nil {
			return nil, err
		}
		opts = append(opts, opcua.AuthCertificate(cert), opcua.AuthPrivateKey(key))
	default:
		opts = append(opts, opcua.AuthAnonymous())
	}
	// 先根据服务器声明的用户认证能力筛选端点，再匹配安全模式和策略。
	eligible := make([]*ua.EndpointDescription, 0, len(endpoints))
	for _, endpoint := range endpoints {
		for _, p := range endpoint.UserIdentityTokens {
			if p.TokenType == token {
				eligible = append(eligible, endpoint)
				break
			}
		}
	}
	ep, err := opcua.SelectEndpoint(eligible, policy, mode)
	if err != nil {
		return nil, err
	}
	if mode != ua.MessageSecurityModeNone {
		cert, err := readCertificate(o.Certificate)
		if err != nil {
			return nil, err
		}
		key, err := readRSAKey(o.Key)
		if err != nil {
			return nil, err
		}
		// 配置服务端证书时，按证书内容校验端点公布的证书。
		if o.TLS.CA != "" {
			server, err := readCertificate(o.TLS.CA)
			if err != nil {
				return nil, err
			}
			if !bytes.Equal(server, ep.ServerCertificate) {
				return nil, fmt.Errorf("OPC UA 服务端证书不匹配")
			}
		}
		opts = append(opts, opcua.Certificate(cert), opcua.PrivateKey(key))
	}
	// 把选中端点的参数放入客户端配置，实际连接失败时清理已创建的客户端。
	opts = append(opts, opcua.SecurityFromEndpoint(ep, token))
	client, err = opcua.NewClient(o.Endpoint, opts...)
	if err != nil {
		return nil, err
	}
	if err = client.Connect(ctx); err != nil {
		d.closeClient(client)
		return nil, err
	}
	return client, nil
}

func readCertificate(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// 兼容 PEM 和已是二进制 DER 的证书文件，统一解析校验后把 DER 字节交给库。
	if b, _ := pem.Decode(raw); b != nil {
		raw = b.Bytes
	}
	if _, err = x509.ParseCertificate(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func readRSAKey(path string) (*rsa.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if b, _ := pem.Decode(raw); b != nil {
		raw = b.Bytes
	}
	// 先尝试 RSA 专用的 PKCS#1 格式，再尝试通用的 PKCS#8 并确认密钥类型为 RSA。
	if k, err := x509.ParsePKCS1PrivateKey(raw); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(raw)
	if err != nil {
		return nil, err
	}
	if key, ok := k.(*rsa.PrivateKey); ok {
		return key, nil
	}
	return nil, fmt.Errorf("OPC UA 需要 RSA 私钥")
}

func (d *opcDevice) closeClient(client *opcua.Client) {
	// 关闭会话使用独立超时，设备上下文已取消时仍能发出关闭请求。
	ctx, cancel := context.WithTimeout(context.Background(), ms(d.options.Timeout))
	defer cancel()
	_ = client.Close(ctx)
}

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

func (d *opcDevice) run() {
	for d.ctx.Err() == nil {
		c, err := d.connect()
		if err != nil {
			if d.ctx.Err() != nil {
				return
			}
			slog.Warn("OPC UA 建立会话失败", "endpoint", d.options.Endpoint, "error", err)
			d.cb.State("CONNECTION_ERROR")
			if !wait(d.ctx, time.Second) {
				return
			}
			continue
		}
		// 连接成功后才向轮询任务发布客户端。订阅维护结束后先撤下客户端，再关闭会话。
		d.client.Store(c)
		d.reconcile(c)
		d.client.Store(nil)
		d.closeClient(c)
	}
}

func (d *opcDevice) reconcile(client *opcua.Client) {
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
		target := map[string]Point{}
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

func (d *opcDevice) subscribe(ctx context.Context, c *opcua.Client, p Point) {
	o := *p.Options.OPCUA
	id, err := ua.ParseNodeID(o.NodeID)
	if err != nil {
		d.cb.Batch(ctx, []Result{p.Result(model.Now(), 0, "DECODE_ERROR")})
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
			d.cb.Batch(ctx, []Result{p.Result(model.Now(), 0, "PROTOCOL_ERROR")})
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
			d.cb.Batch(ctx, []Result{p.Result(model.Now(), 0, "PROTOCOL_ERROR")})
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
				batch := make([]Result, 0, len(message.MonitoredItems))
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
