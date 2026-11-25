package drivers

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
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
	// 同一监听地址只开一个套接字，各设备通过来源 IP 分流。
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
		// 按对端 IP 找到配置中登记的设备，且只接纳仍有效的设备连接。
		address := conn.RemoteAddr().(*net.TCPAddr).IP.String()
		t.mu.Lock()
		d := entry.routes[address]
		if d == nil || d.ctx.Err() != nil {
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

func (d *tcpDevice) Poll(context.Context, Point) (float64, string) { return 0, "PROTOCOL_ERROR" }

func (d *tcpDevice) Close() {
	t := d.mgr
	t.mu.Lock()
	delete(d.listener.routes, d.ip)
	// 最后一个设备注销时才结束共享监听。
	if len(d.listener.routes) == 0 {
		delete(t.listeners, d.address)
		_ = d.listener.Close()
	}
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
	f := d.options.Framing
	delimiter := []byte(f.Delimiter)
	var pending []byte
	var read [16384]byte
	for d.ctx.Err() == nil {
		n, err := conn.Read(read[:])
		// TCP 是字节流，一次读取可能拿到半帧或多帧。先拼到缓存，再尽可能拆出完整帧。
		pending = append(pending, read[:n]...)
		for len(pending) > 0 {
			length, consume, oversize := frame(pending, f, delimiter)
			if oversize {
				slog.Warn("TCP 设备帧过长", "peer", conn.RemoteAddr(), "maxFrameLength", f.MaxFrameLength, "buffered", len(pending))
				state = "FRAME_TOO_LARGE"
				return
			}
			// 半帧留在接收缓存，下一次读取后继续拆帧。
			if consume == 0 {
				break
			}
			at := model.Now()
			// 每帧读取一次当前采集项，从相同帧中取出各项字段，并共享采样时间。
			points := d.load()
			batch := make([]Result, 0, len(points))
			for _, p := range points {
				value, code := p.Field(pending[:length])
				batch = append(batch, p.Result(at, value, code))
			}
			d.cb.Batch(d.ctx, batch)
			pending = pending[consume:]
		}
		// Read 可能同时带回字节和错误，先处理本次可成帧的数据，再结束连接。
		if err != nil {
			if d.ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
				slog.Warn("TCP 设备读取中断", "peer", conn.RemoteAddr(), "error", err)
			}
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
