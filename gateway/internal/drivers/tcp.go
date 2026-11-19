package drivers

import (
	"bytes"
	"context"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type TCP struct {
	mu        sync.Mutex
	listeners map[string]*tcpListener
}

func NewTCP() *TCP { return &TCP{listeners: map[string]*tcpListener{}} }

type tcpListener struct {
	net.Listener
	routes map[string]*tcpDevice
}

type tcpDevice struct {
	pointSet
	ctx         context.Context
	options     model.ConnectionOptions
	cb          Callbacks
	mgr         *TCP
	listener    *tcpListener
	address, ip string
	conn        net.Conn
	wg          sync.WaitGroup
}

func (t *TCP) Open(ctx context.Context, o model.ConnectionOptions, cb Callbacks) (Driver, error) {
	address := net.JoinHostPort(o.ListenHost, strconv.Itoa(int(o.ListenPort)))
	ip := net.ParseIP(o.DeviceIP).String()
	t.mu.Lock()
	defer t.mu.Unlock()
	entry := t.listeners[address]
	if entry == nil {
		listener, err := net.Listen("tcp", address)
		if err != nil {
			return nil, err
		}
		entry = &tcpListener{listener, map[string]*tcpDevice{}}
		t.listeners[address] = entry
		go t.accept(entry)
	}
	d := &tcpDevice{ctx: ctx, options: o, cb: cb, mgr: t, listener: entry, address: address, ip: ip}
	entry.routes[ip] = d
	return d, nil
}

func (t *TCP) accept(entry *tcpListener) {
	for {
		conn, err := entry.Accept()
		if err != nil {
			return
		}
		address := conn.RemoteAddr().(*net.TCPAddr).IP.String()
		t.mu.Lock()
		d := entry.routes[address]
		if d == nil || d.ctx.Err() != nil {
			_ = conn.Close()
			t.mu.Unlock()
			continue
		}
		if d.conn != nil {
			_ = d.conn.Close()
		}
		d.conn = conn
		if tc, ok := conn.(*net.TCPConn); ok {
			idle := ms(d.options.KeepaliveTimeMs)
			if idle == 0 {
				idle = 10 * time.Second
			}
			_ = tc.SetKeepAliveConfig(net.KeepAliveConfig{Enable: true, Idle: idle})
		}
		d.cb.State("OK")
		d.wg.Go(func() { d.read(conn) })
		t.mu.Unlock()
	}
}

func (d *tcpDevice) Poll(context.Context, Point) (float64, string) { return 0, "PROTOCOL_ERROR" }

func (d *tcpDevice) Close() {
	t := d.mgr
	t.mu.Lock()
	delete(d.listener.routes, d.ip)
	if len(d.listener.routes) == 0 {
		delete(t.listeners, d.address)
		_ = d.listener.Close()
	}
	if d.conn != nil {
		_ = d.conn.Close()
		d.conn = nil
	}
	t.mu.Unlock()
	d.wg.Wait()
}

func (d *tcpDevice) read(conn net.Conn) {
	state := "CONNECTION_ERROR"
	defer func() {
		_ = conn.Close()
		d.mgr.mu.Lock()
		defer d.mgr.mu.Unlock()
		if d.conn == conn && d.ctx.Err() == nil {
			d.conn = nil
			d.cb.State(state)
		}
	}()
	f := d.options.Framing
	delimiter := []byte(f.Delimiter)
	var pending []byte
	var read [16384]byte
	for d.ctx.Err() == nil {
		n, err := conn.Read(read[:])
		pending = append(pending, read[:n]...)
		for len(pending) > 0 {
			length, consume, oversize := frame(pending, f, delimiter)
			if oversize {
				state = "FRAME_TOO_LARGE"
				return
			}
			if consume == 0 {
				break
			}
			at := model.Now()
			points := d.load()
			batch := make([]Result, 0, len(points))
			for _, p := range points {
				value, code := p.Field(pending[:length])
				batch = append(batch, p.Result(at, value, code))
			}
			d.cb.Batch(d.ctx, batch)
			pending = pending[consume:]
		}
		if err != nil {
			return
		}
		if len(pending) == 0 {
			pending = nil
		}
	}
}

func frame(data []byte, f model.Framing, delimiter []byte) (length, consume int, oversize bool) {
	if f.Mode == "fixedLength" {
		n := int(f.FrameLength)
		if len(data) < n {
			return 0, 0, false
		}
		return n, n, false
	}
	if end := bytes.Index(data, delimiter); end >= 0 {
		return end, end + len(delimiter), end > int(f.MaxFrameLength)
	}
	if len(data) <= int(f.MaxFrameLength) {
		return 0, 0, false
	}
	// 帧尾可能是跨两次读取的结束符前缀，只对已经确定的内容计算上限。
	for n := min(len(delimiter)-1, len(data)); n > 0; n-- {
		if bytes.HasSuffix(data, delimiter[:n]) {
			return 0, 0, len(data)-n > int(f.MaxFrameLength)
		}
	}
	return 0, 0, true
}
