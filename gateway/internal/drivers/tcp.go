package drivers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type TCP struct {
	mu       sync.Mutex
	address  string
	listener net.Listener
	devices  map[netip.AddrPort]*tcpDevice
}

func NewTCP(ctx context.Context, address string) *TCP {
	t := &TCP{address: address, devices: make(map[netip.AddrPort]*tcpDevice)}
	context.AfterFunc(ctx, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.listener != nil {
			t.listener.Close()
		}
	})
	return t
}

type tcpDevice struct {
	pointSet
	ctx     context.Context
	options model.ConnectionOptions
	cb      Callbacks
	mgr     *TCP
	peer    netip.AddrPort
	conn    net.Conn
	wg      sync.WaitGroup
}

func (t *TCP) Open(ctx context.Context, o model.ConnectionOptions, cb Callbacks) (Driver, error) {
	peer, err := o.TCPDeviceAddress()
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, exists := t.devices[peer]; exists {
		return nil, fmt.Errorf("TCP 设备来源地址重复：%s", peer)
	}
	if t.listener == nil {
		t.listener, err = net.Listen("tcp", t.address)
		if err != nil {
			return nil, err
		}
		go t.accept(t.listener)
	}
	d := &tcpDevice{ctx: ctx, options: o, cb: cb, mgr: t, peer: peer}
	t.devices[peer] = d
	return d, nil
}

func (t *TCP) accept(listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		// 同 IP 的设备先按来源端口精确匹配，剩余连接交给省略端口的设备。
		peer := conn.RemoteAddr().(*net.TCPAddr).AddrPort()
		ip := peer.Addr().WithZone("").Unmap()
		t.mu.Lock()
		d := t.devices[netip.AddrPortFrom(ip, peer.Port())]
		if d == nil {
			d = t.devices[netip.AddrPortFrom(ip, 0)]
		}
		if listener != t.listener || d == nil || d.ctx.Err() != nil {
			_ = conn.Close()
			t.mu.Unlock()
			continue
		}
		// 设备重新连入时由新连接接管，旧连接的读循环随关闭退出。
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
		// 每条设备连接由独立协程读取，监听协程可以继续接收其他设备的连接。
		d.wg.Go(func() { d.read(conn) })
		t.mu.Unlock()
	}
}

func (d *tcpDevice) Close() {
	t := d.mgr
	t.mu.Lock()
	delete(t.devices, d.peer)
	if d.conn != nil {
		_ = d.conn.Close()
		d.conn = nil
	}
	// 读协程退出时也需要这把锁，必须先释放锁再等待它退出。
	t.mu.Unlock()
	d.wg.Wait()
}

func (d *tcpDevice) read(conn net.Conn) {
	state := "CONNECTION_ERROR"
	defer func() {
		_ = conn.Close()
		d.mgr.mu.Lock()
		defer d.mgr.mu.Unlock()
		// 旧连接退出时跳过状态更新，避免覆盖替换连接的状态。
		if d.conn == conn && d.ctx.Err() == nil {
			d.conn = nil
			d.cb.State(state)
		}
	}()
	reader := tcpFrameReader{source: conn}
	for d.ctx.Err() == nil {
		payload, err := reader.readFrame(d.options.Framing)
		if err != nil {
			if errors.Is(err, errFrameTooLarge) {
				state = "FRAME_TOO_LARGE"
			}
			if d.ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
				slog.Warn("TCP 设备读取中断", "peer", conn.RemoteAddr(), "error", err)
			}
			return
		}
		d.cb.Batch(d.ctx, tcpFrameResults(d.load(), payload, ""))
	}
}

var errFrameTooLarge = errors.New("TCP 数据超过配置的帧长上限")

type tcpFrameReader struct {
	source  io.Reader
	pending []byte
	readErr error
	chunk   [16384]byte
}

// 一次只交付一帧，保留同次读取的后续字节。Read 同时返回数据和错误时，先交付完整帧。
func (r *tcpFrameReader) readFrame(f model.Framing) ([]byte, error) {
	delimiter := []byte(f.Delimiter)
	for {
		length, consumed, oversized := frame(r.pending, f, delimiter)
		if oversized {
			return nil, fmt.Errorf("%w：上限 %d 字节", errFrameTooLarge, f.MaxFrameLength)
		}
		if consumed != 0 {
			payload := r.pending[:length]
			r.pending = r.pending[consumed:]
			if len(r.pending) == 0 {
				r.pending = nil
			}
			return payload, nil
		}
		if r.readErr != nil {
			return nil, r.readErr
		}
		var n int
		n, r.readErr = r.source.Read(r.chunk[:])
		r.pending = append(r.pending, r.chunk[:n]...)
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
	// 分隔符计入要从缓存移走的长度，采样解码只使用分隔符前的内容。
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

// 一帧内各功能共享采样时间，每个功能按自己的字节范围、精度和历史开关生成结果。
func tcpFrameResults(points []Point, payload []byte, exchangeCode string) []Result {
	at := model.Now()
	batch := make([]Result, 0, len(points))
	for _, point := range points {
		value, code := 0.0, exchangeCode
		if code == "" {
			value, code = point.Field(payload)
		}
		batch = append(batch, point.Result(at, value, code))
	}
	return batch
}

func (d *tcpDevice) UpdateConnection(o model.ConnectionOptions) {
	d.mgr.mu.Lock()
	defer d.mgr.mu.Unlock()
	if d.options.KeepaliveTimeMs == o.KeepaliveTimeMs {
		return
	}
	d.options.KeepaliveTimeMs = o.KeepaliveTimeMs
	if c, ok := d.conn.(*net.TCPConn); ok {
		idle := ms(o.KeepaliveTimeMs)
		if idle == 0 {
			idle = 10 * time.Second
		}
		if err := c.SetKeepAliveConfig(net.KeepAliveConfig{Enable: true, Idle: idle}); err != nil {
			slog.Warn("更新设备保活失败", "peer", d.peer, "error", err)
		}
	}
}
