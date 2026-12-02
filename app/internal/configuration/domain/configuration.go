package domain

import (
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type View struct {
	Version uint64              `json:"version"`
	Config  model.Configuration `json:"config"`
	Changes []string            `json:"-"`
}

type DeviceEntry struct {
	Device  model.Device
	Version uint64
}
type CommunicationEntry struct {
	Version  uint64
	Config   model.Communication
	DeviceID string
}
type PropertyEntry struct {
	RequestID       string
	Property        model.Property
	CommunicationID string
	Version         uint64
}

type RequestKey struct{ CommunicationID, RequestID string }
type RequestEntry struct {
	Request model.CollectionRequest
	Version uint64
}
type ConfigurationObjectsByID struct {
	Requests       map[RequestKey]RequestEntry
	Devices        map[string]DeviceEntry
	Communications map[string]CommunicationEntry
	Properties     map[model.Key]PropertyEntry
}

func NewConfigurationObjectsByID() ConfigurationObjectsByID {
	return ConfigurationObjectsByID{
		Requests:       make(map[RequestKey]RequestEntry),
		Devices:        make(map[string]DeviceEntry),
		Communications: make(map[string]CommunicationEntry),
		Properties:     make(map[model.Key]PropertyEntry),
	}
}

func CollectConfigurationObjectsByID(c model.Configuration) ConfigurationObjectsByID {
	// 把嵌套配置展开成按标识查找的索引。功能用设备 ID 和功能 ID 共同定位，并保留所属通信配置。
	objects := NewConfigurationObjectsByID()
	for _, d := range c.Devices {
		objects.Devices[d.ID] = DeviceEntry{Device: d}
		for _, comm := range d.Communication {
			objects.Communications[comm.ID] = CommunicationEntry{Config: comm, DeviceID: d.ID}
			for _, r := range comm.Requests {
				objects.Requests[RequestKey{comm.ID, r.ID}] = RequestEntry{Request: r}
				for _, p := range r.Properties {
					objects.Properties[model.Key{Device: d.ID, Property: p.ID}] = PropertyEntry{Property: p, CommunicationID: comm.ID, RequestID: r.ID}
				}
			}
			for _, p := range comm.Subscriptions {
				objects.Properties[model.Key{Device: d.ID, Property: p.ID}] = PropertyEntry{Property: p, CommunicationID: comm.ID}
			}
		}
	}
	return objects
}

func Normalize(id string, c *model.Configuration, assignIDs bool) error {
	if id == "" || c.GatewayID != id {
		return fmt.Errorf("网关标识与请求路径不一致")
	}
	if c.ReportInterval == 0 {
		c.ReportInterval = 1000
	}
	if c.Devices == nil {
		c.Devices = []model.Device{}
	}
	devices := map[string]bool{}
	comms := map[string]bool{}
	// 补全设备归属和草稿标识，同时检查网关内设备与通信配置标识是否重复。
	for i := range c.Devices {
		d := &c.Devices[i]
		if d.GatewayID == "" {
			d.GatewayID = id
		}
		if d.GatewayID != id {
			return fmt.Errorf("设备归属网关错误")
		}
		if d.ID == "" && assignIDs {
			d.ID = model.ID()
		}
		if strings.TrimSpace(d.ID) == "" || devices[d.ID] {
			return fmt.Errorf("设备标识缺失或重复")
		}
		devices[d.ID] = true
		if d.Communication == nil {
			d.Communication = []model.Communication{}
		}
		// 功能 ID 在同一设备内唯一，即使两个功能使用不同的通信连接也要检查重复。
		points := map[string]bool{}
		for j := range d.Communication {
			comm := &d.Communication[j]
			// 通信参数够生成正式标识时用端点生成，尚未填全的草稿可以保留已有标识。
			if endpoint := endpointID(*comm); endpoint != "" {
				comm.ID = endpoint
			}
			if comm.ID == "" && assignIDs {
				comm.ID = model.ID()
			}
			if strings.TrimSpace(comm.ID) == "" || comms[comm.ID] {
				return fmt.Errorf("通信标识缺失或重复")
			}
			comms[comm.ID] = true
			if comm.Config == nil {
				comm.Config = json.RawMessage("{}")
			}
			checkPoints := func(properties []model.Property) error {
				for k := range properties {
					p := &properties[k]
					if strings.TrimSpace(p.ID) == "" || points[p.ID] {
						return fmt.Errorf("功能标识缺失或重复")
					}
					points[p.ID] = true
					if p.Config == nil {
						p.Config = json.RawMessage("{}")
					}
				}
				return nil
			}
			requests := map[string]bool{}
			for k := range comm.Requests {
				r := &comm.Requests[k]
				if r.ID == "" && assignIDs {
					r.ID = model.ID()
				}
				if strings.TrimSpace(r.ID) == "" || requests[r.ID] {
					return fmt.Errorf("请求标识缺失或重复")
				}
				requests[r.ID] = true
				if len(r.Config) == 0 {
					r.Config = json.RawMessage("{}")
				}
				if err := checkPoints(r.Properties); err != nil {
					return err
				}
			}
			if err := checkPoints(comm.Subscriptions); err != nil {
				return err
			}
		}
	}
	return nil
}

func endpointID(c model.Communication) string {
	opts, err := model.ParseConnectionOptions(c.Protocol, c.Config)
	if err != nil {
		return ""
	}
	switch c.Protocol {
	case "MODBUS_TCP":
		o := opts.Modbus
		if o.Host != "" && o.Port != 0 {
			return fmt.Sprintf("MODBUS_TCP:%s:%d", o.Host, o.Port)
		}
	case "TCP_CLIENT":
		o := opts.TCPClient
		if o.Host != "" && o.Port != 0 {
			return "TCP_CLIENT:" + net.JoinHostPort(o.Host, strconv.Itoa(int(o.Port)))
		}
	case "TCP":
		o := opts.TCPServer
		if o.DeviceIP != "" {
			if o.DevicePort == nil {
				return "TCP:" + o.DeviceIP
			}
			return "TCP:" + net.JoinHostPort(o.DeviceIP, strconv.Itoa(int(*o.DevicePort)))
		}
	case "MQTT":
		o := opts.MQTT
		if o.Broker != "" && o.ClientID != "" {
			return "MQTT:" + o.Broker + ":" + o.ClientID
		}
	case "OPC_UA":
		o := opts.OPCUA
		if o.Endpoint != "" {
			return "OPC_UA:" + o.Endpoint
		}
	}
	return ""
}

func Validate(c model.Configuration) error {
	tcp := map[netip.AddrPort]bool{}
	mqttClients := make(map[string]string)
	for _, d := range c.Devices {
		if len(d.Communication) == 0 {
			return fmt.Errorf("设备 %q 至少需要一个通信配置", d.ID)
		}
		for _, comm := range d.Communication {
			for p := range comm.AllProperties() {
				if s := p.DisplayScale; s != nil && !(*s >= 0 && *s <= math.MaxFloat64) {
					return fmt.Errorf("功能 %q 的展示乘数超出范围", p.ID)
				}
			}
			o, err := model.ValidateCommunication(comm)
			if err != nil {
				return fmt.Errorf("通信配置 %q：%w", comm.ID, err)
			}
			// 按驱动实际的路由方式检查冲突。TCP 以来源 IP 和可选端口区分，MQTT 以规范化后的 Broker 端点区分。
			switch comm.Protocol {
			case "TCP":
				key, _ := o.TCPServer.TCPDeviceAddress()
				if tcp[key] {
					return fmt.Errorf("TCP 设备 IP 和端口重复")
				}
				tcp[key] = true
			case "MQTT":
				key := mqttEndpoint(o.MQTT.Broker)
				if previous := mqttClients[key]; previous != "" {
					return fmt.Errorf("通信配置 %q 和 %q 的 MQTT broker 端点重复", previous, comm.ID)
				}
				mqttClients[key] = comm.ID
			}
		}
	}
	return nil
}

func mqttEndpoint(broker string) string {
	u, _ := url.Parse(broker)
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	}
	// 统一端口写法，并将同种传输的协议别名归并。WebSocket 仍用路径区分端点。
	port := strings.TrimLeft(u.Port(), "0")
	addr := net.JoinHostPort(host, port)
	switch u.Scheme {
	case "mqtt", "tcp":
		return "tcp://" + addr
	case "tls", "ssl", "mqtts":
		return "tls://" + addr
	default:
		path := u.EscapedPath()
		if path == "" {
			path = "/"
		}
		return u.Scheme + "://" + addr + path
	}
}

type Change struct {
	Objects ConfigurationObjectsByID
	Version uint64
	Changed bool
}

func Compare(old View, previous ConfigurationObjectsByID, next model.Configuration) Change {
	result := Change{Objects: CollectConfigurationObjectsByID(next), Version: old.Version}
	candidate := old.Version + 1
	affected := map[string]bool{}
	collecting := old.Version == 0 || old.Config.ReportInterval != next.ReportInterval
	changedRequests := map[RequestKey]bool{}
	changedComms := map[string]bool{}
	markParent := func(p PropertyEntry) {
		changedComms[p.CommunicationID] = true
		if p.RequestID != "" {
			changedRequests[RequestKey{p.CommunicationID, p.RequestID}] = true
		}
	}
	for key, p := range result.Objects.Properties {
		before, ok := previous.Properties[key]
		p.Version = before.Version
		if !ok || p.CommunicationID != before.CommunicationID || p.RequestID != before.RequestID || !model.SameProperty(p.Property, before.Property) {
			markParent(p)
			if ok {
				markParent(before)
			}
			if p.RequestID == "" {
				p.Version = candidate
			}
		}
		if p.Property.History() != before.Property.History() || p.Property.Remark != before.Property.Remark || p.Property.Unit != before.Property.Unit || p.Property.Scale() != before.Property.Scale() {
			result.Changed = true
		}
		result.Objects.Properties[key] = p
	}
	for k, p := range previous.Properties {
		if _, ok := result.Objects.Properties[k]; !ok {
			markParent(p)
		}
	}
	for key, r := range result.Objects.Requests {
		old, ok := previous.Requests[key]
		r.Version = old.Version
		if !ok || changedRequests[key] || old.Request.SamplingInterval != r.Request.SamplingInterval || !model.JSONEqual(old.Request.Config, r.Request.Config) {
			r.Version = candidate
			changedComms[key.CommunicationID] = true
		}
		result.Objects.Requests[key] = r
	}
	for key := range previous.Requests {
		if _, ok := result.Objects.Requests[key]; !ok {
			changedComms[key.CommunicationID] = true
		}
	}
	for id, c := range result.Objects.Communications {
		before, ok := previous.Communications[id]
		c.Version = before.Version
		if !ok || changedComms[id] || !model.SameConnection(c.Config, before.Config) {
			c.Version = candidate
			affected[c.DeviceID] = true
		}
		result.Objects.Communications[id] = c
	}
	for id, c := range previous.Communications {
		if _, ok := result.Objects.Communications[id]; !ok {
			affected[c.DeviceID] = true
		}
	}
	for id, d := range result.Objects.Devices {
		before, ok := previous.Devices[id]
		d.Version = before.Version
		if !ok || affected[id] {
			d.Version = candidate
			collecting = true
		}
		if before.Device.Remark != d.Device.Remark {
			result.Changed = true
		}
		result.Objects.Devices[id] = d
	}
	for id := range previous.Devices {
		if _, ok := result.Objects.Devices[id]; !ok {
			collecting = true
		}
	}
	// 只有采集配置发生变化才递增网关版本。仅修改展示字段仍可保存。
	if collecting {
		result.Changed = true
		result.Version = candidate
	}
	return result
}
