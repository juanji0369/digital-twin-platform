package model

import (
	"encoding/json"
	"testing"
)

func TestTCPClientValidatesRequestAndResponseFields(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(*TCPRequest, *PointOptions)
		valid bool
	}{
		{"请求提供周期", func(*TCPRequest, *PointOptions) {}, true},
		{"空请求", func(r *TCPRequest, _ *PointOptions) { r.RequestHex = "" }, false},
		{"半个字节", func(r *TCPRequest, _ *PointOptions) { r.RequestHex = "A" }, false},
		{"非十六进制", func(r *TCPRequest, _ *PointOptions) { r.RequestHex = "GG" }, false},
		{"零周期", func(r *TCPRequest, _ *PointOptions) { r.SamplingInterval = 0 }, false},
		{"重复请求", func(r *TCPRequest, _ *PointOptions) { r.ID = "other" }, false},
		{"未知请求", func(_ *TCPRequest, p *PointOptions) { p.RequestID = "missing" }, false},
		{"越过关联帧", func(_ *TCPRequest, p *PointOptions) { p.RequestID = "other" }, false},
		{"空分隔符", func(r *TCPRequest, _ *PointOptions) { r.Framing.Mode = "delimiter" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, to := uint32(0), uint32(2)
			r := TCPRequest{ID: "read", RequestHex: "00aF", SamplingInterval: 100, Framing: Framing{Mode: "fixedLength", FrameLength: 2, MaxFrameLength: 2}}
			other := r
			other.ID = "other"
			other.Framing.FrameLength = 1
			p := PointOptions{RequestID: "read", ByteFrom: &from, ByteTo: &to, DataType: "text"}
			tc.edit(&r, &p)
			raw, _ := json.Marshal(ConnectionOptions{Host: "device.local", Port: 5000, Timeout: 100, Requests: []TCPRequest{r, other}})
			field, _ := json.Marshal(p)
			opts, err := ValidateCommunication(Communication{Protocol: "TCP_CLIENT", Config: raw, Properties: []Property{{ID: "p", Config: field}}})
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%t: %v", tc.valid, err)
			}
			if tc.valid && string(opts.Requests[0].Bytes) != "\x00\xaf" {
				t.Fatalf("payload %x", opts.Requests[0].Bytes)
			}
		})
	}
}
