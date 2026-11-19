package drivers

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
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
	return &modbusDevice{TCPClientHandler: modbus.NewTCPClientHandler(addr), cb: cb, address: addr, timeout: ms(o.Timeout), idle: idle}, nil
}

func (d *modbusDevice) Poll(ctx context.Context, p Point) (float64, string) {
	o := p.Options
	d.SlaveId = o.SlaveID
	d.request = ctx
	client := modbus.NewClient2(d, d)
	var b []byte
	var err error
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
		var network net.Error
		switch {
		case ctx.Err() != nil:
			return 0, "CONNECTION_ERROR"
		case errors.As(err, &network) && network.Timeout():
			d.cb.State("TIMEOUT")
			return 0, "TIMEOUT"
		case errors.As(err, &network) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
			d.cb.State("CONNECTION_ERROR")
			return 0, "CONNECTION_ERROR"
		default:
			d.cb.State("OK")
			return 0, "PROTOCOL_ERROR"
		}
	}
	d.cb.State("OK")
	if o.FunctionCode <= 2 {
		if len(b) != 1 {
			return 0, "PROTOCOL_ERROR"
		}
		return float64(b[0] & 1), ""
	}
	if len(b) != int(size)*2 {
		return 0, "PROTOCOL_ERROR"
	}
	return decode(b, o.DataType, o.ByteOrder)
}

func (d *modbusDevice) Send(req []byte) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.timer != nil {
		d.timer.Stop()
	}
	d.generation++
	ctx := d.request
	if d.conn == nil {
		dial := net.Dialer{Timeout: d.timeout}
		conn, err := dial.DialContext(ctx, "tcp", d.address)
		if err != nil {
			return nil, err
		}
		d.conn = conn
	}
	conn := d.conn
	cancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(d.timeout))
	raw, err := exchange(conn, req)
	if !cancel() || err != nil {
		_ = conn.Close()
		d.conn = nil
		return raw, err
	}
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
	var header [7]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return nil, err
	}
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
	if d.timer != nil {
		d.timer.Stop()
	}
	if d.conn != nil {
		_ = d.conn.Close()
		d.conn = nil
	}
}
func (d *modbusDevice) Close() { d.mu.Lock(); defer d.mu.Unlock(); d.close() }
