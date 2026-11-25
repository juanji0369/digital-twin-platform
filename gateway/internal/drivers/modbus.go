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

	"github.com/goburrow/modbus"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

// 使用 goburrow 的功能码处理及 MBAP 校验，由传输适配器将配置取消传递给 net.Conn。
type modbusDevice struct {
	pointSet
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

func Modbus(_ context.Context, o model.ConnectionOptions, cb Callbacks) (Driver, error) {
	addr := net.JoinHostPort(o.Host, strconv.Itoa(int(o.Port)))
	idle := ms(o.IdleTimeout)
	if idle == 0 {
		idle = 30 * time.Second
	}
	// 创建驱动时只准备 Modbus 编解码器和连接参数。第一次读取才建立 TCP 连接。
	return &modbusDevice{TCPClientHandler: modbus.NewTCPClientHandler(addr), cb: cb, address: addr, timeout: ms(o.Timeout), idle: idle}, nil
}

func (d *modbusDevice) Poll(ctx context.Context, p Point) (float64, string) {
	o := p.Options
	// 同连接的轮询由调度器串行执行，每次请求可以切换站号。
	d.SlaveId = o.SlaveID
	d.request = ctx
	client := modbus.NewClient2(d, d)
	var b []byte
	var err error
	// 每个 Modbus 寄存器占两个字节。线圈和离散输入按单个位读取，寄存器按数据类型所需数量读取。
	size := uint16(model.Size(o.DataType) / 2)
	switch o.FunctionCode {
	case 1:
		b, err = client.ReadCoils(o.Address, 1)
	case 2:
		b, err = client.ReadDiscreteInputs(o.Address, 1)
	case 3:
		b, err = client.ReadHoldingRegisters(o.Address, size)
	case 4:
		b, err = client.ReadInputRegisters(o.Address, size)
	}
	if err != nil {
		// 按取消、超时、连接故障和协议错误分类。取消的请求直接结束，不把停机当作设备故障。
		if ctx.Err() != nil {
			return 0, "CONNECTION_ERROR"
		}
		slog.Warn("Modbus 读取失败", "address", d.address, "slave", o.SlaveID, "register", o.Address, "error", err)
		var network net.Error
		switch {
		case errors.As(err, &network) && network.Timeout():
			d.cb.State("TIMEOUT")
			return 0, "TIMEOUT"
		case errors.As(err, &network) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
			d.cb.State("CONNECTION_ERROR")
			return 0, "CONNECTION_ERROR"
		default:
			// 设备仍可通信时，错误体现在采集结果上，连接状态保持正常。
			d.cb.State("OK")
			return 0, "PROTOCOL_ERROR"
		}
	}
	d.cb.State("OK")
	if o.FunctionCode <= 2 {
		if len(b) != 1 {
			return 0, "PROTOCOL_ERROR"
		}
		// 线圈读取返回一个按位打包的字节，第一个状态在最低位。
		return float64(b[0] & 1), ""
	}
	if len(b) != int(size)*2 {
		return 0, "PROTOCOL_ERROR"
	}
	return decode(b, o.DataType, o.ByteOrder)
}

func (d *modbusDevice) Send(req []byte) ([]byte, error) {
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
	generation := d.generation
	d.timer = time.AfterFunc(d.idle, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.generation == generation {
			d.close()
		}
	})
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

func (d *modbusDevice) close() {
	// 关闭套接字前停止空闲计时。清空连接句柄后，下次读取会重新拨号。
	if d.timer != nil {
		d.timer.Stop()
	}
	if d.conn != nil {
		_ = d.conn.Close()
		d.conn = nil
	}
}

func (d *modbusDevice) Close() { d.mu.Lock(); defer d.mu.Unlock(); d.close() }
