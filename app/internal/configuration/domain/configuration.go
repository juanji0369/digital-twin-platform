package domain

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type View struct {
	Version uint64              `json:"version"`
	Config  model.Configuration `json:"config"`
	Changes []ItemChange        `json:"-"`
}

type DeviceEntry struct {
	Device  model.Device
	Version uint64
}
type CommunicationEntry struct {
	Config   model.Communication
	DeviceID string
}
type PropertyEntry struct {
	Property        model.Property
	CommunicationID string
	Version         uint64
}

type Index struct {
	Devices        map[string]DeviceEntry
	Communications map[string]CommunicationEntry
	Properties     map[model.Key]PropertyEntry
}

func NewIndex() Index {
	return Index{map[string]DeviceEntry{}, map[string]CommunicationEntry{}, map[model.Key]PropertyEntry{}}
}

func IndexOf(c model.Configuration) Index {
	i := NewIndex()
	for _, d := range c.Devices {
		i.Devices[d.ID] = DeviceEntry{Device: d}
		for _, comm := range d.Communication {
			i.Communications[comm.ID] = CommunicationEntry{comm, d.ID}
			for _, p := range comm.Properties {
				i.Properties[model.Key{Device: d.ID, Property: p.ID}] = PropertyEntry{Property: p, CommunicationID: comm.ID}
			}
		}
	}
	return i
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
		points := map[string]bool{}
		for j := range d.Communication {
			comm := &d.Communication[j]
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
			if comm.Properties == nil {
				comm.Properties = []model.Property{}
			}
			if comm.Config == nil {
				comm.Config = json.RawMessage("{}")
			}
			for k := range comm.Properties {
				p := &comm.Properties[k]
				if strings.TrimSpace(p.ID) == "" || points[p.ID] {
					return fmt.Errorf("功能标识缺失或重复")
				}
				points[p.ID] = true
				if p.Config == nil {
					p.Config = json.RawMessage("{}")
				}
			}
		}
	}
	return nil
}

// 端点完整后使用协议约定的标识；未填完的草稿仍可使用临时标识。
func endpointID(c model.Communication) string {
	o, err := model.DecodeOptions[model.ConnectionOptions](c.Config)
	if err != nil {
		return ""
	}
	switch c.Protocol {
	case "MODBUS_TCP":
		if o.Host != "" && o.Port != 0 {
			return fmt.Sprintf("MODBUS_TCP:%s:%d", o.Host, o.Port)
		}
	case "TCP":
		if o.ListenHost != "" && o.ListenPort != 0 {
			return fmt.Sprintf("TCP:%s:%d", o.ListenHost, o.ListenPort)
		}
	case "MQTT":
		if o.Broker != "" && o.ClientID != "" {
			return "MQTT:" + o.Broker + ":" + o.ClientID
		}
	case "OPC_UA":
		if o.Endpoint != "" {
			return "OPC_UA:" + o.Endpoint
		}
	}
	return ""
}

func Validate(c model.Configuration) error {
	tcp := map[string]bool{}
	mqttClients := make(map[string]string)
	for _, d := range c.Devices {
		if len(d.Communication) == 0 {
			return fmt.Errorf("设备 %q 至少需要一个通信配置", d.ID)
		}
		for _, comm := range d.Communication {
			o, err := model.ValidateCommunication(comm)
			if err != nil {
				return fmt.Errorf("通信配置 %q：%w", comm.ID, err)
			}
			switch comm.Protocol {
			case "TCP":
				key := net.JoinHostPort(net.ParseIP(o.ListenHost).String(), strconv.Itoa(int(o.ListenPort))) + "/" + net.ParseIP(o.DeviceIP).String()
				if tcp[key] {
					return fmt.Errorf("TCP 监听地址与设备 IP 重复")
				}
				tcp[key] = true
			case "MQTT":
				key := mqttEndpoint(o.Broker)
				if previous := mqttClients[key]; previous != "" {
					return fmt.Errorf("通信配置 %q 和 %q 的 MQTT broker 端点重复", previous, comm.ID)
				}
				mqttClients[key] = comm.ID
			}
		}
	}
	return nil
}

// mqttEndpoint 接收已校验的 broker 地址，合并同一传输协议的别名。
func mqttEndpoint(broker string) string {
	u, _ := url.Parse(broker)
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	}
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

type ItemChange struct {
	Kind     string `json:"kind"`
	Action   string `json:"action"`
	ID       string `json:"id"`
	DeviceID string `json:"deviceId,omitempty"`
}

type Change struct {
	Index   Index
	Version uint64
	Changed bool
	Items   []ItemChange
}

// Compare 分别跟踪展示变化和采集影响。只有后者需要推进网关版本。
func Compare(old View, previous Index, next model.Configuration) Change {
	result := Change{Index: IndexOf(next), Version: old.Version}
	candidate := old.Version + 1
	affected := map[string]bool{}
	collecting := old.Version == 0 || old.Config.ReportInterval != next.ReportInterval
	changedComm := map[string]bool{}
	for id, c := range result.Index.Communications {
		before, ok := previous.Communications[id]
		if !ok || !model.SameConnection(c.Config, before.Config) {
			result.Items = append(result.Items, item("communication", ok, id, c.DeviceID))
			changedComm[id] = true
			affected[c.DeviceID] = true
			collecting = true
		}
	}
	for id, c := range previous.Communications {
		if _, ok := result.Index.Communications[id]; !ok {
			result.Items = append(result.Items, ItemChange{"communication", "deleted", id, c.DeviceID})
			affected[c.DeviceID] = true
			collecting = true
		}
	}
	for key, p := range result.Index.Properties {
		before, ok := previous.Properties[key]
		p.Version = before.Version
		fieldsChanged := before.Property.Remark != p.Property.Remark || before.Property.Unit != p.Property.Unit
		if !ok || before.CommunicationID != p.CommunicationID || changedComm[p.CommunicationID] || !model.SameProperty(p.Property, before.Property) {
			p.Version = candidate
			affected[key.Device] = true
			collecting = true
			result.Items = append(result.Items, item("property", ok, key.Property, key.Device))
		} else if fieldsChanged {
			result.Items = append(result.Items, item("property", true, key.Property, key.Device))
		}
		if fieldsChanged {
			result.Changed = true
		}
		result.Index.Properties[key] = p
	}
	for key := range previous.Properties {
		if _, ok := result.Index.Properties[key]; !ok {
			result.Items = append(result.Items, ItemChange{"property", "deleted", key.Property, key.Device})
			affected[key.Device] = true
			collecting = true
		}
	}
	for id, d := range result.Index.Devices {
		before, ok := previous.Devices[id]
		d.Version = before.Version
		if !ok || affected[id] {
			d.Version = candidate
			collecting = true
		}
		if !ok || before.Device.Remark != d.Device.Remark {
			result.Items = append(result.Items, item("device", ok, id, ""))
		}
		if before.Device.Remark != d.Device.Remark {
			result.Changed = true
		}
		result.Index.Devices[id] = d
	}
	for id := range previous.Devices {
		if _, ok := result.Index.Devices[id]; !ok {
			result.Items = append(result.Items, ItemChange{"device", "deleted", id, ""})
			collecting = true
		}
	}
	if old.Config.ReportInterval != next.ReportInterval {
		result.Items = append(result.Items, item("reportInterval", true, next.GatewayID, ""))
	}
	sort.Slice(result.Items, func(i, j int) bool {
		a, b := result.Items[i], result.Items[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.DeviceID != b.DeviceID {
			return a.DeviceID < b.DeviceID
		}
		return a.ID < b.ID
	})
	if collecting {
		result.Changed = true
		result.Version = candidate
	}
	return result
}

func item(kind string, existed bool, id, device string) ItemChange {
	action := "created"
	if existed {
		action = "updated"
	}
	return ItemChange{Kind: kind, Action: action, ID: id, DeviceID: device}
}
