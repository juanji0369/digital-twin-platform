package model

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type ModbusConnectionOptions struct {
	Host                 string
	Port                 uint16
	Timeout, IdleTimeout uint32
}

type TCPClientConnectionOptions struct {
	Host    string
	Port    uint16
	Timeout uint32
}

type TCPServerConnectionOptions struct {
	DeviceIP        string
	DevicePort      *uint16
	Framing         Framing
	KeepaliveTimeMs uint32
}

type TLSFiles struct{ CA, Certificate, Key string }

type MQTTConnectionOptions struct {
	Broker, ClientID, Username, Password string
	Timeout, KeepaliveTimeMs             uint32
	TLS                                  TLSFiles
}

type OPCUAAuth struct{ Type, Username, Password, Certificate, Key string }

type OPCUAConnectionOptions struct {
	Endpoint, SecurityMode, SecurityPolicy string
	Certificate, Key                       string
	Auth                                   OPCUAAuth
	TLS                                    struct{ CA string }
	Timeout, SessionTimeout                uint32
}

// ConnectionOptions 只填充当前协议对应的参数组。配置文件仍使用原有的 JSON 字段。
type ConnectionOptions struct {
	TCPServer *TCPServerConnectionOptions
	TCPClient *TCPClientConnectionOptions
	Modbus    *ModbusConnectionOptions
	MQTT      *MQTTConnectionOptions
	OPCUA     *OPCUAConnectionOptions
}

// ParseConnectionOptions 只解码，草稿即使尚未填齐连接参数也能生成端点标识。
func ParseConnectionOptions(protocol string, raw json.RawMessage) (ConnectionOptions, error) {
	switch protocol {
	case "TCP":
		o, err := DecodeOptions[TCPServerConnectionOptions](raw)
		return ConnectionOptions{TCPServer: &o}, err
	case "TCP_CLIENT":
		o, err := DecodeOptions[TCPClientConnectionOptions](raw)
		return ConnectionOptions{TCPClient: &o}, err
	case "MODBUS_TCP":
		o, err := DecodeOptions[ModbusConnectionOptions](raw)
		return ConnectionOptions{Modbus: &o}, err
	case "MQTT":
		o, err := DecodeOptions[MQTTConnectionOptions](raw)
		return ConnectionOptions{MQTT: &o}, err
	case "OPC_UA":
		o, err := DecodeOptions[OPCUAConnectionOptions](raw)
		return ConnectionOptions{OPCUA: &o}, err
	default:
		return ConnectionOptions{}, fmt.Errorf("未知协议 %q", protocol)
	}
}

// TCPDeviceAddress 将配置和远端地址转换为相同的路由键。端口 0 仅用于匹配任意来源端口。
func (o TCPServerConnectionOptions) TCPDeviceAddress() (netip.AddrPort, error) {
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

func (o TCPServerConnectionOptions) validate() error {
	if _, err := o.TCPDeviceAddress(); err != nil {
		return err
	}
	return o.Framing.validate()
}

func (o TCPClientConnectionOptions) validate() error {
	if strings.TrimSpace(o.Host) == "" || o.Port == 0 || o.Timeout == 0 {
		return fmt.Errorf("TCP Client 需要设备地址、端口、超时和采集请求")
	}
	return nil
}

func (o ModbusConnectionOptions) validate() error {
	if o.Host == "" || o.Port == 0 || o.Timeout == 0 {
		return fmt.Errorf("Modbus TCP 需要 host、port 和 timeout")
	}
	return nil
}

func (o MQTTConnectionOptions) validate() error {
	u, e := url.Parse(o.Broker)
	if e != nil {
		return fmt.Errorf("MQTT broker 地址非法")
	}
	port, e := strconv.ParseUint(u.Port(), 10, 16)
	if e != nil || port == 0 || u.Hostname() == "" || o.ClientID == "" || o.Timeout == 0 || o.KeepaliveTimeMs%1000 != 0 ||
		(u.Scheme != "tcp" && u.Scheme != "mqtt" && u.Scheme != "tls" && u.Scheme != "ssl" && u.Scheme != "mqtts" && u.Scheme != "ws" && u.Scheme != "wss") ||
		(o.TLS.Certificate == "") != (o.TLS.Key == "") {
		return fmt.Errorf("MQTT broker、认证、超时或保活参数非法")
	}
	return nil
}

func (o OPCUAConnectionOptions) validate() error {
	u, e := url.Parse(o.Endpoint)
	if e != nil || u.Scheme != "opc.tcp" || u.Hostname() == "" || o.Timeout == 0 || o.SessionTimeout == 0 {
		return fmt.Errorf("OPC UA endpoint、timeout 或 sessionTimeout 非法")
	}
	if o.Auth.Type != "" && o.Auth.Type != "anonymous" && o.Auth.Type != "username" && o.Auth.Type != "certificate" ||
		o.Auth.Type == "username" && o.Auth.Username == "" ||
		o.Auth.Type == "certificate" && (o.Auth.Certificate == "" || o.Auth.Key == "") {
		return fmt.Errorf("OPC UA auth 非法")
	}
	if o.SecurityMode != "" && !strings.EqualFold(o.SecurityMode, "None") {
		if !strings.EqualFold(o.SecurityMode, "Sign") && !strings.EqualFold(o.SecurityMode, "SignAndEncrypt") ||
			o.SecurityPolicy == "" || o.Certificate == "" || o.Key == "" {
			return fmt.Errorf("OPC UA 安全会话需要模式、策略及客户端证书")
		}
	}
	return nil
}

// CanReuse 判断已校验的连接能否沿用现有套接字或会话。
func (o ConnectionOptions) CanReuse(next ConnectionOptions) bool {
	switch {
	case o.Modbus != nil && next.Modbus != nil:
		return o.Modbus.canReuse(*next.Modbus)
	case o.TCPClient != nil && next.TCPClient != nil:
		return o.TCPClient.canReuse(*next.TCPClient)
	case o.TCPServer != nil && next.TCPServer != nil:
		return o.TCPServer.canReuse(*next.TCPServer)
	case o.MQTT != nil && next.MQTT != nil:
		return o.MQTT.canReuse(*next.MQTT)
	case o.OPCUA != nil && next.OPCUA != nil:
		return o.OPCUA.sessionSettings() == next.OPCUA.sessionSettings()
	default:
		return false
	}
}

func (o ModbusConnectionOptions) canReuse(next ModbusConnectionOptions) bool {
	return o.Host == next.Host && o.Port == next.Port
}

func (o TCPClientConnectionOptions) canReuse(next TCPClientConnectionOptions) bool {
	return o.Host == next.Host && o.Port == next.Port
}

func (o TCPServerConnectionOptions) canReuse(next TCPServerConnectionOptions) bool {
	peer, _ := o.TCPDeviceAddress()
	nextPeer, _ := next.TCPDeviceAddress()
	return peer == nextPeer && o.Framing == next.Framing
}

func (o MQTTConnectionOptions) canReuse(next MQTTConnectionOptions) bool {
	// 超时可热更新。认证、TLS 和保活在建立 MQTT 会话时协商。
	return o.Broker == next.Broker && o.ClientID == next.ClientID && o.Username == next.Username &&
		o.Password == next.Password && o.TLS == next.TLS && o.Keepalive() == next.Keepalive()
}

func (o OPCUAConnectionOptions) sessionSettings() OPCUAConnectionOptions {
	if o.SecurityMode == "" {
		o.SecurityMode = "None"
	}
	o.SecurityMode = strings.ToLower(o.SecurityMode)
	if o.SecurityPolicy == "" {
		o.SecurityPolicy = "None"
	}
	if o.Auth.Type == "" {
		o.Auth.Type = "anonymous"
	}
	return o
}

// HotSettingsChanged 在确认复用后调用。仅当驱动实际使用的热更新参数改变时才进入驱动锁。
func (o ConnectionOptions) HotSettingsChanged(next ConnectionOptions) bool {
	switch {
	case o.Modbus != nil:
		return o.Modbus.Timeout != next.Modbus.Timeout || o.Modbus.IdleDuration() != next.Modbus.IdleDuration()
	case o.TCPClient != nil:
		return o.TCPClient.Timeout != next.TCPClient.Timeout
	case o.TCPServer != nil:
		return o.TCPServer.Keepalive() != next.TCPServer.Keepalive()
	case o.MQTT != nil:
		return o.MQTT.Timeout != next.MQTT.Timeout
	default:
		return false
	}
}

func (o ModbusConnectionOptions) IdleDuration() time.Duration {
	if o.IdleTimeout == 0 {
		return 30 * time.Second
	}
	return time.Duration(o.IdleTimeout) * time.Millisecond
}

func keepaliveDuration(milliseconds uint32) time.Duration {
	if milliseconds == 0 {
		return 10 * time.Second
	}
	return time.Duration(milliseconds) * time.Millisecond
}

func (o MQTTConnectionOptions) Keepalive() time.Duration { return keepaliveDuration(o.KeepaliveTimeMs) }
func (o TCPServerConnectionOptions) Keepalive() time.Duration {
	return keepaliveDuration(o.KeepaliveTimeMs)
}
