package drivers

import (
	"context"
	"errors"
	"io"
	"net"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

func TestTCPServerFramesConcurrentClientsIndependently(t *testing.T) {
	server := NewTCPServer(t.Context(), "127.0.0.1:0")
	frames := make(chan float64, 3)
	points := []collection.Point{{Options: model.PointOptions{ByteField: &model.ByteFieldOptions{ByteFrom: new(uint32(0)), ByteTo: new(uint32(2)), DataType: "text"}}}}
	rule, err := server.Open(t.Context(), model.ConnectionOptions{TCPServer: &model.TCPServerConnectionOptions{
		DeviceIP: "127.0.0.1", Framing: model.Framing{Mode: "fixedLength", FrameLength: 2},
	}}, points, Callbacks{Batch: func(_ context.Context, results []collection.Result) { frames <- *results[0].Sample.Value }})
	if err != nil {
		t.Fatal(err)
	}
	defer rule.Close()

	dial := func() net.Conn {
		t.Helper()
		c, err := net.Dial("tcp", server.listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	write := func(c net.Conn, s string) {
		t.Helper()
		if _, err := c.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(want float64) {
		t.Helper()
		select {
		case got := <-frames:
			if got != want {
				t.Fatalf("got %v, want %v", got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing frame %v", want)
		}
	}
	a := dial()
	write(a, "123")
	expect(12)
	b := dial()
	write(b, "56")
	expect(56)
	write(a, "4")
	expect(34)
}

// scriptedListener records accept attempts in virtual time.
type scriptedListener struct {
	net.Listener
	attempts []time.Time
	cancel   context.CancelFunc
}

func (l *scriptedListener) Accept() (net.Conn, error) {
	l.attempts = append(l.attempts, time.Now())
	if len(l.attempts) == 12 {
		l.cancel()
	}
	return nil, &net.OpError{Op: "accept", Net: "tcp", Err: syscall.EMFILE}
}

func TestAcceptBackoffIsBoundedAndCancelable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		listener := &scriptedListener{cancel: cancel}
		server := &TCPServer{ctx: ctx}
		server.accept(listener)
		if len(listener.attempts) != 12 {
			t.Fatalf("accept attempts = %d", len(listener.attempts))
		}
		delay := 5 * time.Millisecond
		for i := 1; i < len(listener.attempts); i++ {
			if got := listener.attempts[i].Sub(listener.attempts[i-1]); got != delay {
				t.Fatalf("attempt %d delay %v, want %v", i, got, delay)
			}
			delay = min(2*delay, time.Second)
		}
		if elapsed := time.Since(listener.attempts[11]); elapsed != 0 {
			t.Fatalf("shutdown waited %v", elapsed)
		}
	})
}

func TestTCPServerRejectsExcessClientsAndReleasesSlot(t *testing.T) {
	server := NewTCPServer(t.Context(), "127.0.0.1:0")
	// 留一个真实名额，避免测试本身耗尽进程的文件描述符。
	server.activeClients = maxTCPServerClients - 1
	received := make(chan struct{}, 1)
	rule, err := server.Open(t.Context(), model.ConnectionOptions{TCPServer: &model.TCPServerConnectionOptions{DeviceIP: "127.0.0.1", Framing: model.Framing{Mode: "fixedLength", FrameLength: 1}}}, []collection.Point{{PropertyID: "p"}}, Callbacks{Batch: func(context.Context, []collection.Result) { received <- struct{}{} }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rule.Close)
	dial := func() net.Conn {
		t.Helper()
		c, err := net.DialTimeout("tcp", server.listener.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	first := dial()
	if _, err := first.Write([]byte("a")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-received:
	case <-time.After(time.Second):
		t.Fatal("first client was not admitted")
	}
	excess := dial()
	if err := excess.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var data [1]byte
	if _, err := excess.Read(data[:]); !errors.Is(err, io.EOF) {
		t.Fatalf("expected server to close excess connection, got %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	rule.(*tcpServerDriver).wg.Wait()
	// Reader cleanup waits for the reader to exit before returning.
	if server.activeClients != maxTCPServerClients-1 {
		t.Fatalf("remaining clients %d", server.activeClients)
	}
}
