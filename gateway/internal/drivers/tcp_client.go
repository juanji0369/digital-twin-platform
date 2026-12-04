package drivers

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/juanji0369/digital-twin-platform/gateway/internal/collection"
	"github.com/juanji0369/digital-twin-platform/internal/model"
)

type tcpClientDriver struct {
	address string
	timeout atomic.Uint32
	cb      Callbacks
	mu      sync.Mutex
	conn    net.Conn
	reader  *tcpFrameReader
}

func OpenTCPClient(_ context.Context, options model.ConnectionOptions, _ []collection.Point, cb Callbacks) (Driver, error) {
	client := &tcpClientDriver{address: net.JoinHostPort(options.TCPClient.Host, strconv.Itoa(int(options.TCPClient.Port))), cb: cb}
	client.UpdateConnection(options)
	return client, nil
}

func (d *tcpClientDriver) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.conn != nil {
		d.conn.Close()
		d.conn = nil
		d.reader = nil
	}
}

func (d *tcpClientDriver) PollRequest(ctx context.Context, request model.RequestOptions, points []collection.Point) {
	payload, err := d.exchange(ctx, request)
	if ctx.Err() != nil {
		return
	}
	state, code := "OK", ""
	if err != nil {
		slog.Warn("TCP 请求失败", "address", d.address, "error", err)
		var network net.Error
		switch {
		case errors.As(err, &network) && network.Timeout():
			state, code = "TIMEOUT", "TIMEOUT"
		case errors.Is(err, errFrameTooLarge):
			state, code = "FRAME_TOO_LARGE", "PROTOCOL_ERROR"
		default:
			state, code = "CONNECTION_ERROR", "CONNECTION_ERROR"
		}
	}
	d.cb.State(state)
	d.cb.Batch(ctx, tcpFrameResults(points, payload, code))
}

func (d *tcpClientDriver) exchange(ctx context.Context, request model.RequestOptions) (payload []byte, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	timeout := ms(d.timeout.Load())
	if d.conn == nil {
		dialer := net.Dialer{Timeout: timeout}
		d.conn, err = dialer.DialContext(ctx, "tcp", d.address)
		if err != nil {
			return nil, err
		}
		d.reader = &tcpFrameReader{source: d.conn}
	}
	conn := d.conn
	// 调度器取消在途请求时直接中断读写。失败的连接不再复用，避免迟到的响应被下一条请求读取。
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer func() {
		if !stop() || err != nil {
			conn.Close()
			d.conn = nil
			d.reader = nil
		}
	}()
	if err = conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return nil, err
	}
	if _, err = conn.Write(request.Bytes); err != nil {
		return nil, err
	}

	return d.reader.readFrame(request.Framing)
}

func (d *tcpClientDriver) UpdateConnection(o model.ConnectionOptions) {
	d.timeout.Store(o.TCPClient.Timeout)
}
