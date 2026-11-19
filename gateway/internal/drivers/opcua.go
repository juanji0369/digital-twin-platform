package drivers

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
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
	options model.ConnectionOptions
	client  atomic.Pointer[opcua.Client]
	wake    chan struct{}
	wg      sync.WaitGroup
}

func OPCUA(ctx context.Context, o model.ConnectionOptions, cb Callbacks) (Driver, error) {
	ctx, cancel := context.WithCancel(ctx)
	d := &opcDevice{ctx: ctx, cancel: cancel, cb: cb, options: o, wake: make(chan struct{}, 1)}
	d.wg.Go(d.run)
	return d, nil
}

func (d *opcDevice) signal() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}
func (d *opcDevice) Update(points []Point) { d.pointSet.Update(points); d.signal() }
func (d *opcDevice) Close()                { d.cancel(); d.wg.Wait() }

func (d *opcDevice) Poll(ctx context.Context, p Point) (float64, string) {
	c := d.client.Load()
	if c == nil || c.State() != opcua.Connected {
		return 0, "CONNECTION_ERROR"
	}
	id, err := ua.ParseNodeID(p.Options.NodeID)
	if err != nil {
		return 0, "DECODE_ERROR"
	}
	ctx, cancel := context.WithTimeout(ctx, ms(d.options.Timeout))
	defer cancel()
	resp, err := c.Read(ctx, &ua.ReadRequest{TimestampsToReturn: ua.TimestampsToReturnBoth,
		NodesToRead: []*ua.ReadValueID{{NodeID: id, AttributeID: ua.AttributeIDValue}}})
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ua.StatusBadTimeout) {
		return 0, "TIMEOUT"
	}
	if err != nil {
		if c.State() != opcua.Connected {
			return 0, "CONNECTION_ERROR"
		}
		return 0, "PROTOCOL_ERROR"
	}
	if len(resp.Results) != 1 {
		return 0, "PROTOCOL_ERROR"
	}
	return opcValue(resp.Results[0])
}

func opcValue(value *ua.DataValue) (float64, string) {
	if value == nil || uint32(value.Status)&0xc0000000 != 0 {
		return 0, "PROTOCOL_QUALITY_BAD"
	}
	if value.Value == nil {
		return 0, "DECODE_ERROR"
	}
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
			switch state {
			case opcua.Connected:
				d.cb.State("OK")
				d.signal()
			case opcua.Disconnected, opcua.Reconnecting, opcua.Closed:
				d.cb.State("CONNECTION_ERROR")
				d.signal()
			}
		})}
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
	ctx, cancel := context.WithTimeout(context.Background(), ms(d.options.Timeout))
	defer cancel()
	_ = client.Close(ctx)
}

type opcSubscription struct {
	options model.PointOptions
	cancel  context.CancelFunc
	done    chan struct{}
}

func sameMonitor(a, b model.PointOptions) bool {
	return a.NodeID == b.NodeID && a.PublishingInterval == b.PublishingInterval && a.SamplingInterval == b.SamplingInterval
}

func (d *opcDevice) run() {
	for d.ctx.Err() == nil {
		c, err := d.connect()
		if err != nil {
			d.cb.State("CONNECTION_ERROR")
			if !wait(d.ctx, time.Second) {
				return
			}
			continue
		}
		d.client.Store(c)
		d.reconcile(c)
		d.client.Store(nil)
		d.closeClient(c)
	}
}

func (d *opcDevice) reconcile(client *opcua.Client) {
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
		target := map[string]Point{}
		for _, p := range d.load() {
			if p.Options.Mode == "subscribe" {
				target[p.Property.ID] = p
			}
		}
		for id, s := range live {
			p, ok := target[id]
			if !ok || !sameMonitor(s.options, p.Options) {
				stop(s)
				delete(live, id)
				continue
			}
			select {
			case <-s.done:
				delete(live, id)
			default:
			}
		}
		if client.State() == opcua.Connected {
			for id, p := range target {
				if _, ok := live[id]; ok {
					continue
				}
				ctx, cancel := context.WithCancel(d.ctx)
				done := make(chan struct{})
				live[id] = opcSubscription{p.Options, cancel, done}
				go func() { defer close(done); d.subscribe(ctx, client, p) }()
			}
		}
		select {
		case <-d.ctx.Done():
			return
		case <-d.wake:
		case <-ticker.C:
		}
	}
}

func (d *opcDevice) subscribe(ctx context.Context, c *opcua.Client, p Point) {
	o := p.Options
	id, err := ua.ParseNodeID(o.NodeID)
	if err != nil {
		d.cb.Batch(ctx, []Result{p.Result(model.Now(), 0, "DECODE_ERROR")})
		return
	}
	notify := make(chan *opcua.PublishNotificationData, 16)
	setup, cancel := context.WithTimeout(ctx, ms(d.options.Timeout))
	defer cancel()
	sub, err := c.Subscribe(setup, &opcua.SubscriptionParameters{Interval: ms(o.PublishingInterval)}, notify)
	if err != nil {
		if ctx.Err() == nil {
			d.cb.Batch(ctx, []Result{p.Result(model.Now(), 0, "PROTOCOL_ERROR")})
		}
		return
	}
	defer func() {
		stop, done := context.WithTimeout(context.Background(), ms(d.options.Timeout))
		defer done()
		_ = sub.Cancel(stop)
	}()
	request := opcua.NewMonitoredItemCreateRequestWithDefaults(id, ua.AttributeIDValue, 1)
	request.RequestedParameters.SamplingInterval = float64(o.SamplingInterval)
	resp, err := sub.Monitor(setup, ua.TimestampsToReturnBoth, request)
	if err != nil || len(resp.Results) != 1 || resp.Results[0].StatusCode != ua.StatusOK {
		if ctx.Err() == nil {
			d.cb.Batch(ctx, []Result{p.Result(model.Now(), 0, "PROTOCOL_ERROR")})
		}
		return
	}
	cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case data := <-notify:
			if data == nil || data.Error != nil {
				return
			}
			message, ok := data.Value.(*ua.DataChangeNotification)
			if !ok {
				continue
			}
			at := model.Now()
			for _, latest := range d.load() {
				if latest.Property.ID != p.Property.ID || latest.Options.Mode != "subscribe" || !sameMonitor(o, latest.Options) {
					continue
				}
				batch := make([]Result, 0, len(message.MonitoredItems))
				for _, v := range message.MonitoredItems {
					n, code := opcValue(v.Value)
					batch = append(batch, latest.Result(at, n, code))
				}
				d.cb.Batch(ctx, batch)
				break
			}
		}
	}
}
