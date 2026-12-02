package storage

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"
)

// 连接池使用有网络读写时限的连接。数据库断联时，lib/pq 的取消请求也可能无法送达。
func openDatabase(dsn string, timeout time.Duration) (*sql.DB, error) {
	// lib/pq 只接受整秒的 connect_timeout，并在认证完成后清除建连期限。
	// 先启用这段握手期限，再由拨号器按毫秒收紧到 App 的配置值。
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		options, err := pq.ParseURL(dsn)
		if err != nil {
			return nil, err
		}
		dsn = options
	}
	seconds := (timeout + time.Second - 1) / time.Second
	connector, err := pq.NewConnector(fmt.Sprintf("%s connect_timeout=%d", dsn, int64(seconds)))
	if err != nil {
		return nil, err
	}
	connector.Dialer(databaseDialer{Dialer: net.Dialer{Timeout: timeout}})
	return sql.OpenDB(connector), nil
}

type databaseDialer struct {
	net.Dialer
}

func (d databaseDialer) Dial(network, address string) (net.Conn, error) {
	return d.DialContext(context.Background(), network, address)
}

func (d databaseDialer) DialTimeout(network, address string, timeout time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return d.DialContext(ctx, network, address)
}

func (d databaseDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	handshakeDeadline := time.Now().Add(d.Timeout)
	c, err := d.Dialer.DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	return &databaseConn{Conn: c, timeout: d.Timeout, deadline: handshakeDeadline}, nil
}

type databaseConn struct {
	net.Conn
	timeout  time.Duration
	mu       sync.Mutex
	deadline time.Time
}

func (c *databaseConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !t.IsZero() && !c.deadline.IsZero() && c.deadline.Before(t) {
		t = c.deadline
	}
	c.deadline = t
	return c.Conn.SetDeadline(t)
}

func (c *databaseConn) setIODeadline(set func(time.Time) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := time.Now().Add(c.timeout)
	if !c.deadline.IsZero() && c.deadline.Before(t) {
		t = c.deadline
	}
	return set(t)
}

func (c *databaseConn) Read(b []byte) (int, error) {
	if err := c.setIODeadline(c.Conn.SetReadDeadline); err != nil {
		return 0, err
	}
	return c.Conn.Read(b)
}

func (c *databaseConn) Write(b []byte) (int, error) {
	if err := c.setIODeadline(c.Conn.SetWriteDeadline); err != nil {
		return 0, err
	}
	return c.Conn.Write(b)
}
