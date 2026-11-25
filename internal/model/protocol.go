package model

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/ohler55/ojg/jp"
)

type Range struct{ Min, Max *float64 }
type TLSFiles struct{ CA, Certificate, Key string }
type Framing struct {
	Mode, Delimiter             string
	FrameLength, MaxFrameLength uint32
}
type TCPRequest struct {
	ID               string
	RequestHex       string
	Bytes            []byte `json:"-"`
	SamplingInterval uint32
	Framing          Framing
}

func (f Framing) validate() error {
	if f.MaxFrameLength == 0 ||
		(f.Mode != "delimiter" && f.Mode != "fixedLength") ||
		(f.Mode == "delimiter" && f.Delimiter == "") ||
		(f.Mode == "fixedLength" && (f.FrameLength == 0 || f.FrameLength > f.MaxFrameLength)) {
		return fmt.Errorf("TCP 分帧参数非法")
	}
	return nil
}

type ConnectionOptions struct {
	Host                                                  string
	Port                                                  uint16
	Timeout, IdleTimeout, KeepaliveTimeMs, SessionTimeout uint32
	Broker, ClientID, Username, Password                  string
	TLS                                                   TLSFiles
	Endpoint, SecurityMode, SecurityPolicy                string
	Auth                                                  struct{ Type, Username, Password, Certificate, Key string }
	Certificate, Key                                      string
	DeviceIP                                              string
	DevicePort                                            *uint16
	Framing                                               Framing
	Requests                                              []TCPRequest
}

// TCPDeviceAddress 将配置和远端地址转换为相同的路由键。端口 0 仅用于匹配任意来源端口。
func (o ConnectionOptions) TCPDeviceAddress() (netip.AddrPort, error) {
	ip, err := netip.ParseAddr(o.DeviceIP)
	if err != nil || ip.Zone() != "" {
		return netip.AddrPort{}, fmt.Errorf("设备 IP 非法：%q", o.DeviceIP)
	}
	var port uint16
	if o.DevicePort != nil {
		port = *o.DevicePort
		if port == 0 {
			return netip.AddrPort{}, fmt.Errorf("设备端口须在 1 至 65535 之间")
		}
	}
	return netip.AddrPortFrom(ip.Unmap(), port), nil
}

type PointOptions struct {
	SlaveID, FunctionCode                uint8
	Address                              uint16
	DataType, ByteOrder, Encoding        string
	ValidRange                           *Range
	Topic                                string
	QOS                                  uint8
	PayloadType, ValuePath               string
	ByteFrom, ByteTo                     *uint32
	NodeID, Mode, RequestID              string
	PublishingInterval, SamplingInterval uint32
}

func DecodeOptions[T any](raw json.RawMessage) (T, error) {
	var out T
	if len(raw) == 0 || raw[0] != '{' {
		return out, fmt.Errorf("config 必须为对象")
	}
	return out, json.Unmarshal(raw, &out)
}

func Size(kind string) int {
	switch kind {
	case "int16", "uint16":
		return 2
	case "int32", "uint32", "float32":
		return 4
	case "int64", "uint64", "float64":
		return 8
	default:
		return 0
	}
}

func ValidOrder(size int, value string) bool {
	switch size {
	case 2:
		return value == "AB" || value == "BA"
	case 4:
		return value == "ABCD" || value == "BADC" || value == "CDAB" || value == "DCBA"
	case 8:
		return value == "ABCDEFGH" || value == "BADCFEHG" || value == "GHEFCDAB" || value == "HGFEDCBA"
	}
	return false
}

func ValidateCommunication(c Communication) (ConnectionOptions, error) {
	o, err := DecodeOptions[ConnectionOptions](c.Config)
	if err != nil {
		return o, err
	}
	var responseFrames map[string]Framing
	switch c.Protocol {
	case "TCP":
		if _, err := o.TCPDeviceAddress(); err != nil {
			return o, err
		}
		if err := o.Framing.validate(); err != nil {
			return o, err
		}
	case "TCP_CLIENT":
		if strings.TrimSpace(o.Host) == "" || o.Port == 0 || o.Timeout == 0 || len(o.Requests) == 0 {
			return o, fmt.Errorf("TCP Client 需要设备地址、端口、超时和采集请求")
		}
		responseFrames = make(map[string]Framing, len(o.Requests))
		for i := range o.Requests {
			request := &o.Requests[i]
			if _, exists := responseFrames[request.ID]; exists || strings.TrimSpace(request.ID) == "" {
				return o, fmt.Errorf("TCP 请求 ID 缺失或重复：%q", request.ID)
			}
			request.Bytes, err = hex.DecodeString(request.RequestHex)
			if err != nil || len(request.Bytes) == 0 {
				return o, fmt.Errorf("TCP 请求 %q 的 requestHex 须为完整的十六进制字节", request.ID)
			}
			if request.SamplingInterval == 0 {
				return o, fmt.Errorf("TCP 请求 %q 需要正数采样间隔", request.ID)
			}
			if err := request.Framing.validate(); err != nil {
				return o, fmt.Errorf("TCP 请求 %q：%w", request.ID, err)
			}
			responseFrames[request.ID] = request.Framing
		}
	case "MODBUS_TCP":
		if o.Host == "" || o.Port == 0 || o.Timeout == 0 {
			return o, fmt.Errorf("Modbus TCP 需要 host、port 和 timeout")
		}
	case "MQTT":
		u, e := url.Parse(o.Broker)
		if e != nil {
			return o, fmt.Errorf("MQTT broker 地址非法")
		}
		port, e := strconv.ParseUint(u.Port(), 10, 16)
		if e != nil || port == 0 || u.Hostname() == "" || o.ClientID == "" || o.Timeout == 0 || o.KeepaliveTimeMs%1000 != 0 ||
			(u.Scheme != "tcp" && u.Scheme != "mqtt" && u.Scheme != "tls" && u.Scheme != "ssl" && u.Scheme != "mqtts" && u.Scheme != "ws" && u.Scheme != "wss") ||
			(o.TLS.Certificate == "") != (o.TLS.Key == "") {
			return o, fmt.Errorf("MQTT broker、认证、超时或保活参数非法")
		}
	case "OPC_UA":
		u, e := url.Parse(o.Endpoint)
		if e != nil || u.Scheme != "opc.tcp" || u.Hostname() == "" || o.Timeout == 0 || o.SessionTimeout == 0 {
			return o, fmt.Errorf("OPC UA endpoint、timeout 或 sessionTimeout 非法")
		}
		if o.Auth.Type != "" && o.Auth.Type != "anonymous" && o.Auth.Type != "username" && o.Auth.Type != "certificate" ||
			o.Auth.Type == "username" && o.Auth.Username == "" ||
			o.Auth.Type == "certificate" && (o.Auth.Certificate == "" || o.Auth.Key == "") {
			return o, fmt.Errorf("OPC UA auth 非法")
		}
		if o.SecurityMode != "" && !strings.EqualFold(o.SecurityMode, "None") {
			if !strings.EqualFold(o.SecurityMode, "Sign") && !strings.EqualFold(o.SecurityMode, "SignAndEncrypt") ||
				o.SecurityPolicy == "" || o.Certificate == "" || o.Key == "" {
				return o, fmt.Errorf("OPC UA 安全会话需要模式、策略及客户端证书")
			}
		}
	default:
		return o, fmt.Errorf("未知协议 %q", c.Protocol)
	}
	if len(c.Properties) == 0 {
		return o, fmt.Errorf("通信配置至少需要一个功能")
	}
	for _, p := range c.Properties {
		if err := validatePoint(c.Protocol, o.Framing, responseFrames, p); err != nil {
			return o, fmt.Errorf("功能 %q：%w", p.ID, err)
		}
	}
	return o, nil
}

func validatePoint(protocol string, frame Framing, responseFrames map[string]Framing, p Property) error {
	o, err := DecodeOptions[PointOptions](p.Config)
	if err != nil {
		return err
	}
	if p.TransformType != "" && p.TransformType != "float32" && p.TransformType != "float64" ||
		p.SamplingInterval != nil && *p.SamplingInterval == 0 {
		return fmt.Errorf("精度或采样周期非法")
	}
	if r := o.ValidRange; r != nil && (r.Min != nil && !Finite(*r.Min) || r.Max != nil && !Finite(*r.Max) ||
		r.Min != nil && r.Max != nil && *r.Min > *r.Max) {
		return fmt.Errorf("有效范围非法")
	}
	poll := protocol == "MODBUS_TCP" || protocol == "OPC_UA" && o.Mode == "poll"
	if poll && p.SamplingInterval == nil {
		return fmt.Errorf("轮询功能需要采样周期")
	}
	switch protocol {
	case "MODBUS_TCP":
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(p.Config, &fields)
		if len(fields["slaveId"]) == 0 || len(fields["address"]) == 0 || o.SlaveID > 247 ||
			o.FunctionCode < 1 || o.FunctionCode > 4 ||
			(o.FunctionCode <= 2 && o.DataType != "bool") ||
			(o.FunctionCode >= 3 && (!ValidOrder(Size(o.DataType), o.ByteOrder) || int(o.Address)+Size(o.DataType)/2 > 65536)) {
			return fmt.Errorf("Modbus 功能码、地址、类型或字节序非法")
		}
	case "OPC_UA":
		if o.NodeID == "" || o.Mode != "poll" && o.Mode != "subscribe" ||
			o.Mode == "subscribe" && (o.PublishingInterval == 0 || o.SamplingInterval == 0) {
			return fmt.Errorf("OPC UA 节点或读取方式非法")
		}
	case "MQTT":
		if o.Topic == "" || o.QOS > 2 {
			return fmt.Errorf("MQTT topic 或 qos 非法")
		}
		for i, level := range strings.Split(o.Topic, "/") {
			if strings.ContainsAny(level, "+#") && level != "+" && level != "#" ||
				level == "#" && i != strings.Count(o.Topic, "/") {
				return fmt.Errorf("MQTT topic 通配符非法")
			}
		}
		if o.PayloadType == "json" {
			expr, e := jp.ParseString(o.ValuePath)
			if e != nil || len(expr) == 0 || !strings.HasPrefix(o.ValuePath, "$") {
				return fmt.Errorf("MQTT valuePath 非法")
			}
			return nil
		}
		if o.PayloadType != "bytes" {
			return fmt.Errorf("MQTT payloadType 非法")
		}
		fallthrough
	case "TCP", "TCP_CLIENT":
		if protocol == "TCP_CLIENT" {
			var exists bool
			frame, exists = responseFrames[o.RequestID]
			if !exists {
				return fmt.Errorf("关联的 TCP 请求不存在：%q", o.RequestID)
			}
		}
		if o.ByteFrom == nil || o.ByteTo == nil || *o.ByteFrom >= *o.ByteTo {
			return fmt.Errorf("字段字节范围非法")
		}
		if protocol != "MQTT" && (*o.ByteTo > frame.MaxFrameLength || frame.Mode == "fixedLength" && *o.ByteTo > frame.FrameLength) {
			return fmt.Errorf("字段超出帧长度")
		}
		if o.DataType == "text" && (o.Encoding == "" || strings.EqualFold(o.Encoding, "utf-8")) {
			return nil
		}
		size := Size(o.DataType)
		if !ValidOrder(size, o.ByteOrder) || *o.ByteTo-*o.ByteFrom != uint32(size) {
			return fmt.Errorf("字段类型、长度或字节序非法")
		}
	}
	return nil
}
