package model

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ohler55/ojg/jp"
)

type Range struct{ Min, Max *float64 }
type Framing struct {
	Mode, Delimiter             string
	FrameLength, MaxFrameLength uint32
}
type RequestOptions struct {
	SlaveID                uint8
	FunctionCode           uint8
	StartAddress, Quantity uint16
	RequestHex             string
	Bytes                  []byte `json:"-"`
	SamplingInterval       uint32
	Framing                Framing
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

type ModbusPointOptions struct {
	Offset              uint16
	DataType, ByteOrder string
}

type ByteFieldOptions struct {
	ByteFrom, ByteTo              *uint32
	DataType, ByteOrder, Encoding string
}

type MQTTPointOptions struct {
	Topic                  string
	QOS                    uint8
	PayloadType, ValuePath string
}

type OPCUAPointOptions struct {
	NodeID             string
	PublishingInterval uint32
}

// 运行时只保留当前协议需要的参数。TCP 和 MQTT 的字节载荷共用字段解码规则。
type PointOptions struct {
	ValidRange *Range
	Modbus     *ModbusPointOptions
	ByteField  *ByteFieldOptions
	MQTT       *MQTTPointOptions
	OPCUA      *OPCUAPointOptions
}

func ParsePointOptions(protocol string, raw json.RawMessage) (PointOptions, error) {
	switch protocol {
	case "TCP", "TCP_CLIENT":
		o, err := DecodeOptions[struct {
			ByteFieldOptions
			ValidRange *Range
		}](raw)
		return PointOptions{ByteField: &o.ByteFieldOptions, ValidRange: o.ValidRange}, err
	case "MODBUS_TCP":
		o, err := DecodeOptions[struct {
			ModbusPointOptions
			ValidRange *Range
		}](raw)
		return PointOptions{Modbus: &o.ModbusPointOptions, ValidRange: o.ValidRange}, err
	case "OPC_UA":
		o, err := DecodeOptions[struct {
			OPCUAPointOptions
			ValidRange *Range
		}](raw)
		return PointOptions{OPCUA: &o.OPCUAPointOptions, ValidRange: o.ValidRange}, err
	case "MQTT":
		o, err := DecodeOptions[struct {
			MQTTPointOptions
			*ByteFieldOptions
			ValidRange *Range
		}](raw)
		return PointOptions{MQTT: &o.MQTTPointOptions, ByteField: o.ByteFieldOptions, ValidRange: o.ValidRange}, err
	default:
		return PointOptions{}, fmt.Errorf("未知协议 %q", protocol)
	}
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
	o, err := ParseConnectionOptions(c.Protocol, c.Config)
	if err != nil {
		return o, err
	}
	var subscriptionFrame Framing
	switch c.Protocol {
	case "TCP":
		err = o.TCPServer.validate()
		subscriptionFrame = o.TCPServer.Framing
	case "TCP_CLIENT":
		err = o.TCPClient.validate()
	case "MODBUS_TCP":
		err = o.Modbus.validate()
	case "MQTT":
		err = o.MQTT.validate()
	case "OPC_UA":
		err = o.OPCUA.validate()
	}
	if err != nil {
		return o, err
	}
	if len(c.Requests)+len(c.Subscriptions) == 0 {
		return o, fmt.Errorf("通信配置至少需要一个功能")
	}
	if len(c.Subscriptions) > 0 && (c.Protocol == "MODBUS_TCP" || c.Protocol == "TCP_CLIENT") || len(c.Requests) > 0 && (c.Protocol == "MQTT" || c.Protocol == "TCP") {
		return o, fmt.Errorf("采集方式与协议不符")
	}
	for _, r := range c.Requests {
		req, err := ParseRequest(c.Protocol, r)
		if err != nil {
			return o, fmt.Errorf("请求 %q：%w", r.ID, err)
		}
		for _, p := range r.Properties {
			if err := validatePoint(c.Protocol, req.Framing, &req, p); err != nil {
				return o, fmt.Errorf("请求 %q 功能 %q：%w", r.ID, p.ID, err)
			}
		}
	}
	for _, p := range c.Subscriptions {
		if err := validatePoint(c.Protocol, subscriptionFrame, nil, p); err != nil {
			return o, fmt.Errorf("功能 %q：%w", p.ID, err)
		}
	}
	return o, nil
}

func ParseRequest(protocol string, r CollectionRequest) (RequestOptions, error) {
	o, err := DecodeOptions[RequestOptions](r.Config)
	if err != nil {
		return o, err
	}
	o.SamplingInterval = r.SamplingInterval
	if strings.TrimSpace(r.ID) == "" || r.SamplingInterval == 0 || len(r.Properties) == 0 {
		return o, fmt.Errorf("需要请求 ID、正数采样间隔和至少一个功能")
	}
	switch protocol {
	case "MODBUS_TCP":
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(r.Config, &fields)
		if string(fields["slaveId"]) == "" || string(fields["slaveId"]) == "null" || string(fields["startAddress"]) == "" || string(fields["startAddress"]) == "null" || o.SlaveID > 247 || o.FunctionCode < 1 || o.FunctionCode > 4 || o.Quantity == 0 || o.Quantity > 2000 || o.FunctionCode >= 3 && o.Quantity > 125 || int(o.StartAddress)+int(o.Quantity) > 65536 {
			return o, fmt.Errorf("Modbus 请求参数或读取范围非法")
		}
	case "TCP_CLIENT":
		o.Bytes, err = hex.DecodeString(o.RequestHex)
		if err != nil || len(o.Bytes) == 0 {
			return o, fmt.Errorf("请求内容须为完整十六进制字节")
		}
		err = o.Framing.validate()
	}
	return o, err
}

func validatePoint(protocol string, frame Framing, req *RequestOptions, p Property) error {
	options, err := ParsePointOptions(protocol, p.Config)
	if err != nil {
		return err
	}
	if p.TransformType != "" && p.TransformType != "float32" && p.TransformType != "float64" {
		return fmt.Errorf("精度非法")
	}
	if r := options.ValidRange; r != nil && (r.Min != nil && !Finite(*r.Min) || r.Max != nil && !Finite(*r.Max) ||
		r.Min != nil && r.Max != nil && *r.Min > *r.Max) {
		return fmt.Errorf("有效范围非法")
	}
	switch protocol {
	case "MODBUS_TCP":
		o := options.Modbus
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(p.Config, &fields)
		width := Size(o.DataType) / 2
		if req.FunctionCode <= 2 {
			if o.DataType != "bool" {
				return fmt.Errorf("位读取需要 bool 类型")
			}
			width = 1
		} else if !ValidOrder(width*2, o.ByteOrder) {
			return fmt.Errorf("Modbus 类型或字节序非法")
		}
		if len(fields["offset"]) == 0 || string(fields["offset"]) == "null" || int(o.Offset)+width > int(req.Quantity) {
			return fmt.Errorf("功能取值超出请求范围或缺少偏移")
		}
	case "OPC_UA":
		o := options.OPCUA
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(p.Config, &fields)
		if o.NodeID == "" || fields["publishingInterval"] != nil && (req != nil || o.PublishingInterval == 0) {
			return fmt.Errorf("OPC UA 节点或发布间隔非法")
		}
	case "MQTT":
		o := options.MQTT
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
		o := options.ByteField
		if o == nil || o.ByteFrom == nil || o.ByteTo == nil || *o.ByteFrom >= *o.ByteTo {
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
