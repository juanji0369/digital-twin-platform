package drivers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/juanji0369/digital-twin-platform/gateway/internal/collection"

	"github.com/juanji0369/digital-twin-platform/internal/model"
)

const maxTCPServerClients = 128

type TCPServer struct {
	ctx           context.Context
	activeClients int
	mu            sync.Mutex
	address       string
	listener      net.Listener
	rules         map[netip.AddrPort]*tcpServerDriver
}

func NewTCPServer(ctx context.Context, address string) *TCPServer {
	t := &TCPServer{ctx: ctx, address: address, rules: make(map[netip.AddrPort]*tcpServerDriver)}
	context.AfterFunc(ctx, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.listener != nil {
			t.listener.Close()
		}
	})
	return t
}

type tcpServerDriver struct {
	pointSet
	ctx     context.Context
	options model.TCPServerConnectionOptions
	cb      Callbacks
	mgr     *TCPServer
	peer    netip.AddrPort
	clients map[net.Conn]struct{}
	wg      sync.WaitGroup
}

func (t *TCPServer) Open(ctx context.Context, o model.ConnectionOptions, points []collection.Point, cb Callbacks) (Driver, error) {
	peer, err := o.TCPServer.TCPDeviceAddress()
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.ctx.Err(); err != nil {
		return nil, err
	}
	if _, exists := t.rules[peer]; exists {
		return nil, fmt.Errorf("TCP 设备来源地址重复：%s", peer)
	}
	if t.listener == nil {
		t.listener, err = net.Listen("tcp", t.address)
		if err != nil {
			return nil, err
		}
		go t.accept(t.listener)
	}
	rule := &tcpServerDriver{
		ctx: ctx, mgr: t, cb: cb,
		peer: peer, options: *o.TCPServer,
		clients: make(map[net.Conn]struct{}),
	}
	// 注册后监听协程即可交付首帧，采集点必须先就绪。
	rule.pointSet.Update(points)
	t.rules[peer] = rule
	return rule, nil
}

func (t *TCPServer) accept(listener net.Listener) {
	const initialDelay = 5 * time.Millisecond
	delay := initialDelay
	for t.ctx.Err() == nil {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) || t.ctx.Err() != nil {
				return
			}
			slog.Warn("TCP 监听接入失败，稍后重试", "error", err, "delay", delay)
			if !wait(t.ctx, delay) {
				return
			}
			delay = min(delay*2, time.Second)
			continue
		}
		delay = initialDelay
		// 同 IP 的设备先按来源端口精确匹配，剩余连接交给省略端口的设备。
		peer := conn.RemoteAddr().(*net.TCPAddr).AddrPort()
		ip := peer.Addr().WithZone("").Unmap()
		t.mu.Lock()
		d := t.rules[netip.AddrPortFrom(ip, peer.Port())]
		if d == nil {
			d = t.rules[netip.AddrPortFrom(ip, 0)]
		}
		if t.activeClients >= maxTCPServerClients || listener != t.listener || d == nil || d.ctx.Err() != nil {
			_ = conn.Close()
			t.mu.Unlock()
			continue
		}
		t.activeClients++
		d.clients[conn] = struct{}{}
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetKeepAliveConfig(net.KeepAliveConfig{Enable: true, Idle: d.options.Keepalive()})
		}
		// 每条设备连接由独立协程读取，监听协程可以继续接收其他设备的连接。
		d.wg.Go(func() { d.read(conn) })
		t.mu.Unlock()
	}
}

func (d *tcpServerDriver) Close() {
	t := d.mgr
	t.mu.Lock()
	delete(t.rules, d.peer)
	for conn := range d.clients {
		_ = conn.Close()
	}
	// 读协程退出时也需要这把锁，必须先释放锁再等待它退出。
	t.mu.Unlock()
	d.wg.Wait()
}

func (d *tcpServerDriver) read(conn net.Conn) {
	defer func() {
		_ = conn.Close()
		d.mgr.mu.Lock()
		delete(d.clients, conn)
		d.mgr.activeClients--
		d.mgr.mu.Unlock()
	}()
	reader := tcpFrameReader{source: conn}
	for d.ctx.Err() == nil {
		payload, err := reader.readFrame(d.options.Framing)
		if err != nil {
			if d.ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
				slog.Warn("TCP 设备读取中断", "peer", conn.RemoteAddr(), "error", err)
			}
			return
		}
		d.cb.Batch(d.ctx, tcpFrameResults(d.load(), payload, ""))
	}
}

func (d *tcpServerDriver) UpdateConnection(o model.ConnectionOptions) {
	d.mgr.mu.Lock()
	defer d.mgr.mu.Unlock()
	d.options.KeepaliveTimeMs = o.TCPServer.KeepaliveTimeMs
	for conn := range d.clients {
		c, ok := conn.(*net.TCPConn)
		if !ok {
			continue
		}
		if err := c.SetKeepAliveConfig(net.KeepAliveConfig{Enable: true, Idle: d.options.Keepalive()}); err != nil {
			slog.Warn("更新设备保活失败", "peer", d.peer, "error", err)
		}
	}
}
