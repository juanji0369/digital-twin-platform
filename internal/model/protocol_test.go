package model

import (
	"encoding/json"
	"testing"
)

func TestTCPClientValidatesRequestAndResponseFields(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(*RequestOptions, *ByteFieldOptions)
		valid bool
	}{
		{"请求提供周期", func(*RequestOptions, *ByteFieldOptions) {}, true},
		{"空请求", func(r *RequestOptions, _ *ByteFieldOptions) { r.RequestHex = "" }, false},
		{"半个字节", func(r *RequestOptions, _ *ByteFieldOptions) { r.RequestHex = "A" }, false},
		{"非十六进制", func(r *RequestOptions, _ *ByteFieldOptions) { r.RequestHex = "GG" }, false},
		{"零周期", func(r *RequestOptions, _ *ByteFieldOptions) { r.SamplingInterval = 0 }, false},
		{"越过关联帧", func(_ *RequestOptions, p *ByteFieldOptions) { *p.ByteTo = 3 }, false},
		{"空分隔符", func(r *RequestOptions, _ *ByteFieldOptions) { r.Framing.Mode = "delimiter" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, to := uint32(0), uint32(2)
			r := RequestOptions{RequestHex: "00aF", SamplingInterval: 100, Framing: Framing{Mode: "fixedLength", FrameLength: 2, MaxFrameLength: 2}}
			p := ByteFieldOptions{ByteFrom: &from, ByteTo: &to, DataType: "text"}
			tc.edit(&r, &p)
			raw, _ := json.Marshal(TCPClientConnectionOptions{Host: "device.local", Port: 5000, Timeout: 100})
			field, _ := json.Marshal(p)
			params, _ := json.Marshal(r)
			request := CollectionRequest{ID: "read", SamplingInterval: r.SamplingInterval, Config: params, Properties: []Property{{ID: "p", Config: field}}}
			_, err := ValidateCommunication(Communication{Protocol: "TCP_CLIENT", Config: raw, Requests: []CollectionRequest{request}})
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%t: %v", tc.valid, err)
			}
			opts, _ := ParseRequest("TCP_CLIENT", request)
			if tc.valid && string(opts.Bytes) != "\x00\xaf" {
				t.Fatalf("payload %x", opts.Bytes)
			}
		})
	}
}

func TestModbusRequestBoundsAndTypes(t *testing.T) {
	for _, tc := range []struct {
		code, start, quantity, offset int
		kind, order                   string
		ok                            bool
	}{
		{3, 65532, 4, 0, "float64", "GHEFCDAB", true}, {3, 65532, 4, 1, "uint64", "ABCDEFGH", false},
		{4, 65533, 4, 0, "int64", "HGFEDCBA", false}, {4, 0, 125, 124, "uint16", "AB", true}, {4, 0, 126, 0, "uint16", "AB", false},
		{1, 0, 2000, 1999, "bool", "", true}, {2, 0, 2001, 0, "bool", "", false}, {2, 0, 1, 0, "uint16", "AB", false},
	} {
		parameters, _ := json.Marshal(map[string]int{"slaveId": 0, "functionCode": tc.code, "startAddress": tc.start, "quantity": tc.quantity})
		fields, _ := json.Marshal(map[string]any{"offset": tc.offset, "dataType": tc.kind, "byteOrder": tc.order})
		_, err := ValidateCommunication(Communication{Protocol: "MODBUS_TCP", Config: json.RawMessage(`{"host":"device","port":502,"timeout":2000}`), Requests: []CollectionRequest{{ID: "r", SamplingInterval: 10, Config: parameters, Properties: []Property{{ID: "p", Config: fields}}}}})
		if (err == nil) != tc.ok {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}

func TestConnectionSettingsChanges(t *testing.T) {
	for _, tc := range []struct {
		name, protocol, before, after string
		reuse, update                 bool
	}{
		{"Modbus 超时热更新", "MODBUS_TCP", `{"host":"d","port":502,"timeout":1}`, `{"host":"d","port":502,"timeout":2}`, true, true},
		{"Modbus 等效空闲超时", "MODBUS_TCP", `{"host":"d"}`, `{"host":"d","idleTimeout":30000}`, true, false},
		{"TCP Client 端口改变", "TCP_CLIENT", `{"host":"d","port":42}`, `{"host":"d","port":43}`, false, false},
		{"TCP 来源端口相等", "TCP", `{"deviceIp":"127.0.0.1","devicePort":42}`, `{"deviceIp":"::ffff:127.0.0.1","devicePort":42,"keepaliveTimeMs":20000}`, true, true},
		{"TCP 来源端口改变", "TCP", `{"deviceIp":"127.0.0.1"}`, `{"deviceIp":"127.0.0.1","devicePort":42}`, false, false},
		{"MQTT 等效保活", "MQTT", `{}`, `{"keepaliveTimeMs":10000}`, true, false},
		{"MQTT 保活改变", "MQTT", `{}`, `{"keepaliveTimeMs":20000}`, false, false},
		{"MQTT 证书改变", "MQTT", `{}`, `{"tls":{"certificate":"client.crt","key":"client.key"}}`, false, false},
		{"OPC UA 默认会话参数", "OPC_UA", `{}`, `{"securityMode":"NONE","securityPolicy":"None","auth":{"type":"anonymous"}}`, true, false},
		{"OPC UA 服务端证书改变", "OPC_UA", `{}`, `{"tls":{"ca":"server.crt"}}`, false, false},
		{"OPC UA 客户端证书改变", "OPC_UA", `{}`, `{"certificate":"client.crt","key":"client.key"}`, false, false},
		{"OPC UA 身份证书改变", "OPC_UA", `{}`, `{"auth":{"type":"certificate","certificate":"user.crt","key":"user.key"}}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, err := ParseConnectionOptions(tc.protocol, json.RawMessage(tc.before))
			if err != nil {
				t.Fatal(err)
			}
			after, err := ParseConnectionOptions(tc.protocol, json.RawMessage(tc.after))
			if err != nil {
				t.Fatal(err)
			}
			if reuse := before.CanReuse(after); reuse != tc.reuse {
				t.Fatalf("CanReuse = %t", reuse)
			}
			if tc.reuse && before.HotSettingsChanged(after) != tc.update {
				t.Fatalf("HotSettingsChanged 应为 %t", tc.update)
			}
		})
	}
}
