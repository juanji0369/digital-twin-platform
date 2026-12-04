package drivers

import (
	"net"
	"testing"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"

	"github.com/gopcua/opcua/ua"
)

func TestTCPFrameSplitsAndLimits(t *testing.T) {
	delimiter := []byte("\r\n")
	f := model.Framing{Mode: "delimiter", MaxFrameLength: 3}
	tests := []struct {
		raw             string
		length, consume int
		tooLarge        bool
	}{
		{"123\r", 0, 0, false},
		{"123\r\n456\r\n", 3, 5, false},
		{"1234", 0, 0, true},
		{"1234\r\n", 4, 6, true},
		{"12\r3", 0, 0, true},
		{"\r\n", 0, 2, false},
	}
	for _, v := range tests {
		l, n, large := frame([]byte(v.raw), f, delimiter)
		if l != v.length || n != v.consume || large != v.tooLarge {
			t.Errorf("%q: got %d/%d/%t", v.raw, l, n, large)
		}
	}
	fixed := model.Framing{Mode: "fixedLength", FrameLength: 2, MaxFrameLength: 2}
	for _, input := range []string{"", "1", "1234"} {
		_, n, large := frame([]byte(input), fixed, nil)
		if large || n != min(len(input)/2, 1)*2 {
			t.Errorf("fixed %q: consumed %d", input, n)
		}
	}
}

func TestConversionPreservesZeroAndQuality(t *testing.T) {
	value, code := decode([]byte{0x56, 0x78, 0x12, 0x34}, "uint32", "CDAB")
	if code != "" || value != 305419896 {
		t.Fatalf("word order %v %q", value, code)
	}
	value, code = jsonField([]byte(`{"values":[{"n":0},{"n":12}]}`), "$.values[0].n")
	p := collection.Point{DeviceID: "d", PropertyID: "p"}
	result := p.Result(model.Now(), value, code)
	if result.Sample.Value == nil || *result.Sample.Value != 0 {
		t.Fatalf("zero result %+v", result)
	}
	if _, code = jsonField([]byte(`[1,2]`), "$[*]"); code != "DECODE_ERROR" {
		t.Fatalf("ambiguous JSON result %q", code)
	}
	if _, code = opcValue("i=1", &ua.DataValue{Status: ua.StatusUncertain, Value: ua.MustVariant(float64(1))}); code != "PROTOCOL_QUALITY_BAD" {
		t.Fatalf("invalid quality %q", code)
	}
}

func TestTextFieldOverflow(t *testing.T) {
	from, to := uint32(0), uint32(5)
	p := collection.Point{Options: model.PointOptions{ByteField: &model.ByteFieldOptions{ByteFrom: &from, ByteTo: &to, DataType: "text"}}}
	if _, code := field(p, []byte("1e999")); code != "CONVERSION_ERROR" {
		t.Fatal(code)
	}
	if _, code := field(p, []byte("hello")); code != "DECODE_ERROR" {
		t.Fatal(code)
	}
}

func TestModbusUpdateArmsMissingIdleTimer(t *testing.T) {
	conn, peer := net.Pipe()
	defer peer.Close()
	d := &modbusDriver{conn: conn}
	defer d.Close()
	d.UpdateConnection(model.ConnectionOptions{Modbus: &model.ModbusConnectionOptions{Timeout: 500, IdleTimeout: 60000}})
	if d.timer == nil || d.idle != time.Minute || d.timeout != 500*time.Millisecond {
		t.Fatal("热更新应为已建立的连接设置空闲定时器和读写超时")
	}
}
