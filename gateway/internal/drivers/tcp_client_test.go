package drivers

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

func TestTCPClientRequestBatchesAndReconnects(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	// 第一条连接依次处理三个请求，第三次故意不响应；第四个请求必须使用新连接。
	served := make(chan error, 1)
	go func() {
		for _, requests := range []string{"ABC", "D"} {
			conn, err := listener.Accept()
			if err != nil {
				served <- err
				return
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(3 * time.Second))
			for _, want := range []byte(requests) {
				var command [1]byte
				if _, err = io.ReadFull(conn, command[:]); err != nil {
					served <- err
					return
				}
				if command[0] != want {
					served <- io.ErrUnexpectedEOF
					return
				}
				switch want {
				case 'A':
					conn.Write([]byte("12\r"))
					conn.Write([]byte("\n"))
				case 'B', 'D':
					conn.Write([]byte("34"))
				}
			}
		}
		served <- nil
	}()
	var state string
	var batch []collection.Result
	driver, err := OpenTCPClient(t.Context(), model.ConnectionOptions{TCPClient: &model.TCPClientConnectionOptions{Host: "127.0.0.1", Port: uint16(listener.Addr().(*net.TCPAddr).Port), Timeout: 200}}, nil, Callbacks{
		State: func(s string) { state = s }, Batch: func(_ context.Context, b []collection.Result) { batch = b },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	client := driver.(RequestPoller)
	offset := [3]uint32{0, 1, 2}
	var points []collection.Point
	for i, id := range []string{"p", "q"} {
		points = append(points, collection.Point{SampleMeta: collection.SampleMeta{Version: 7}, DeviceID: "d", PropertyID: id, Options: model.PointOptions{ByteField: &model.ByteFieldOptions{ByteFrom: &offset[i], ByteTo: &offset[i+1], DataType: "text"}}})
	}
	for _, command := range []byte("ABCD") {
		framing := model.Framing{Mode: "fixedLength", FrameLength: 2, MaxFrameLength: 2}
		if command == 'A' {
			framing.Mode = "delimiter"
			framing.Delimiter = "\r\n"
		}
		client.PollRequest(t.Context(), model.RequestOptions{Bytes: []byte{command}, Framing: framing}, points)
		if len(batch) != 2 || batch[0].Sample.Timestamp != batch[1].Sample.Timestamp || batch[0].Version != 7 {
			t.Fatalf("request %c: %+v", command, batch)
		}
		for i, r := range batch {
			if command == 'C' {
				if state != "TIMEOUT" || r.Sample.Code != "TIMEOUT" || r.Sample.Value != nil {
					t.Fatalf("timeout: %+v %s", r, state)
				}
			} else {
				want := 3 + i
				if command == 'A' {
					want = 1 + i
				}
				if state != "OK" || r.Sample.Value == nil || *r.Sample.Value != float64(want) {
					t.Fatalf("request %c: %+v %s", command, r, state)
				}
			}
		}
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}
