package drivers

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"

	"github.com/goburrow/modbus"
)

// 使用 goburrow 的功能码处理及 MBAP 校验，由传输适配器将配置取消传递给 net.Conn。
type modbusDriver struct {
	*modbus.TCPClientHandler
	cb            Callbacks
	address       string
	timeout, idle time.Duration
	mu            sync.Mutex
	conn          net.Conn
	timer         *time.Timer
	generation    uint64
	request       context.Context
}

func Modbus(_ context.Context, opts model.ConnectionOptions, _ []collection.Point, cb Callbacks) (Driver, error) {
	o := opts.Modbus
	addr := net.JoinHostPort(o.Host, strconv.Itoa(int(o.Port)))
	idle := o.IdleDuration()
	// 创建驱动时只准备 Modbus 编解码器和连接参数。第一次读取才建立 TCP 连接。
	return &modbusDriver{TCPClientHandler: modbus.NewTCPClientHandler(addr), cb: cb, address: addr, timeout: ms(o.Timeout), idle: idle}, nil
}

func (d *modbusDriver) PollRequest(ctx context.Context, o model.RequestOptions, points []collection.Point) {
	data, code := d.readRequest(ctx, o)
	if ctx.Err() != nil {
		return
	}
	at := model.Now()
	batch := make([]collection.Result, 0, len(points))
	for _, p := range points {
		var value float64
		quality := code
		if quality == "" {
			offset := int(p.Options.Modbus.Offset)
			if o.FunctionCode <= 2 {
				value = float64((data[offset/8] >> uint(offset%8)) & 1)
			} else {
				start := offset * 2
				value, quality = decode(data[start:start+model.Size(p.Options.Modbus.DataType)], p.Options.Modbus.DataType, p.Options.Modbus.ByteOrder)
			}
		}
		batch = append(batch, p.Result(at, value, quality))
	}
	d.cb.Batch(ctx, batch)
}

func (d *modbusDriver) readRequest(ctx context.Context, o model.RequestOptions) ([]byte, string) {
	// 同连接的轮询由调度器串行执行，每次请求可以切换站号。
	d.SlaveId = o.SlaveID
	d.request = ctx
	client := modbus.NewClient2(d, d)
	var b []byte
	var err error
	// 一次读取整个请求范围，下属功能从同一响应取位或寄存器。
	switch o.FunctionCode {
	case 1:
		b, err = client.ReadCoils(o.StartAddress, o.Quantity)
	case 2:
		b, err = client.ReadDiscreteInputs(o.StartAddress, o.Quantity)
	case 3:
		b, err = client.ReadHoldingRegisters(o.StartAddress, o.Quantity)
	case 4:
		b, err = client.ReadInputRegisters(o.StartAddress, o.Quantity)
	}
	if err != nil {
		// 按取消、超时、连接故障和协议错误分类。取消的请求直接结束，不把停机当作设备故障。
		if ctx.Err() != nil {
			return nil, "CONNECTION_ERROR"
		}
		slog.Warn("Modbus 读取失败", "address", d.address, "slave", o.SlaveID, "register", o.StartAddress, "error", err)
		var network net.Error
		switch {
		case errors.As(err, &network) && network.Timeout():
			d.cb.State("TIMEOUT")
			return nil, "TIMEOUT"
		case errors.As(err, &network) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
			d.cb.State("CONNECTION_ERROR")
			return nil, "CONNECTION_ERROR"
		default:
			// 设备仍可通信时，错误体现在采集结果上，连接状态保持正常。
			d.cb.State("OK")
			return nil, "PROTOCOL_ERROR"
		}
	}
	d.cb.State("OK")
	expected := int(o.Quantity) * 2
	if o.FunctionCode <= 2 {
		expected = (int(o.Quantity) + 7) / 8
	}
	if len(b) != expected {
		return nil, "PROTOCOL_ERROR"
	}
	return b, ""
}

func (d *modbusDriver) Send(req []byte) ([]byte, error) {
	// 连接、空闲定时器和请求代次共享这把锁，避免计时回调和读取同时改动套接字。
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.timer != nil {
		d.timer.Stop()
	}
	d.generation++
	ctx := d.request
	// 优先复用现有连接，连接已关闭时才按当前请求的上下文重新拨号。
	if d.conn == nil {
		dial := net.Dialer{Timeout: d.timeout}
		conn, err := dial.DialContext(ctx, "tcp", d.address)
		if err != nil {
			return nil, err
		}
		d.conn = conn
	}
	conn := d.conn
	// 把配置取消传到阻塞中的套接字读取，避免旧轮询拖住切换。
	cancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(d.timeout))
	raw, err := exchange(conn, req)
	// 取消回调已开始或本次交换失败时，关闭并丢弃该连接，让下一次读取重新拨号。
	if !cancel() || err != nil {
		_ = conn.Close()
		d.conn = nil
		return raw, err
	}
	// 用请求代次区分空闲定时器，避免旧定时器关闭正在复用的连接。
	d.armIdleTimer()
	return raw, err
}

func exchange(conn net.Conn, req []byte) ([]byte, error) {
	if _, err := conn.Write(req); err != nil {
		return nil, err
	}
	// TCP 可能把报文拆成多次读取。先用 ReadFull 读满七字节报文头，再从报文头确定还要读多少。
	var header [7]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return nil, err
	}
	// MBAP 长度包含已经读到的单元标识，剩余负载长度需减一。
	n := int(binary.BigEndian.Uint16(header[4:6])) - 1
	if n <= 0 || n > 253 {
		return nil, fmt.Errorf("Modbus TCP 报文长度非法")
	}
	data := make([]byte, len(header)+n)
	copy(data, header[:])
	_, err := io.ReadFull(conn, data[len(header):])
	return data, err
}

func (d *modbusDriver) close() {
	// 关闭套接字前停止空闲计时。清空连接句柄后，下次读取会重新拨号。
	if d.timer != nil {
		d.timer.Stop()
	}
	if d.conn != nil {
		_ = d.conn.Close()
		d.conn = nil
	}
}

func (d *modbusDriver) Close() { d.mu.Lock(); defer d.mu.Unlock(); d.close() }

func (d *modbusDriver) armIdleTimer() {
	generation := d.generation
	d.timer = time.AfterFunc(d.idle, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.generation == generation {
			d.close()
		}
	})
}

func (d *modbusDriver) UpdateConnection(opts model.ConnectionOptions) {
	d.mu.Lock()
	defer d.mu.Unlock()
	o := opts.Modbus
	d.timeout = ms(o.Timeout)
	idle := o.IdleDuration()
	if idle != d.idle {
		d.idle = idle
		if d.conn != nil {
			d.generation++
			if d.timer != nil {
				d.timer.Stop()
			}
			d.armIdleTimer()
		}
	}
}
