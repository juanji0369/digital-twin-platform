package model

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"iter"
	"math"
	"time"
)

func Now() uint64 { return uint64(time.Now().UnixMilli()) }

func ID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type Configuration struct {
	Name           string   `json:"name"`
	GatewayID      string   `json:"gatewayId"`
	ReportInterval uint32   `json:"reportInterval"`
	Devices        []Device `json:"devices"`
}

type Device struct {
	ID            string          `json:"id"`
	GatewayID     string          `json:"gatewayId"`
	Remark        string          `json:"remark,omitempty"`
	Communication []Communication `json:"communication"`
}

type Communication struct {
	ID            string              `json:"id"`
	Protocol      string              `json:"protocol"`
	Config        json.RawMessage     `json:"config"`
	Requests      []CollectionRequest `json:"requests,omitempty"`
	Subscriptions []Property          `json:"subscriptions,omitempty"`
}

// AllProperties 遍历设备状态、目录和展示乘数共同使用的功能集合。
func (c Communication) AllProperties() iter.Seq[Property] {
	return func(yield func(Property) bool) {
		for _, r := range c.Requests {
			for _, p := range r.Properties {
				if !yield(p) {
					return
				}
			}
		}
		for _, p := range c.Subscriptions {
			if !yield(p) {
				return
			}
		}
	}
}

type CollectionRequest struct {
	ID               string
	SamplingInterval uint32
	Config           json.RawMessage
	Properties       []Property
}

// HTTP 和本地文件将协议参数放在请求顶层，数据库和 gRPC 独立保存这部分 JSON。
func (r *CollectionRequest) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for _, field := range []struct {
		name   string
		target any
	}{{"id", &r.ID}, {"samplingInterval", &r.SamplingInterval}, {"properties", &r.Properties}} {
		if value, ok := fields[field.name]; ok {
			if err := json.Unmarshal(value, field.target); err != nil {
				return err
			}
			delete(fields, field.name)
		}
	}
	var err error
	r.Config, err = json.Marshal(fields)
	return err
}
func (r CollectionRequest) MarshalJSON() ([]byte, error) {
	fields := map[string]any{}
	if len(r.Config) > 0 {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(r.Config, &raw); err != nil {
			return nil, err
		}
		for k, v := range raw {
			fields[k] = v
		}
	}
	fields["id"] = r.ID
	fields["samplingInterval"] = r.SamplingInterval
	properties := r.Properties
	if properties == nil {
		properties = []Property{}
	}
	fields["properties"] = properties
	return json.Marshal(fields)
}

type Property struct {
	ID           string   `json:"id"`
	Remark       string   `json:"remark,omitempty"`
	DisplayScale *float64 `json:"displayScale,omitempty"`
	Unit         string   `json:"unit,omitempty"`

	TransformType    string          `json:"transformType,omitempty"`
	ReportAllSamples bool            `json:"reportAllSamples,omitempty"`
	PriorityReport   bool            `json:"priorityReport,omitempty"`
	StoreHistory     *bool           `json:"storeHistory,omitempty"`
	Config           json.RawMessage `json:"config"`
}

// Scale 返回展示乘数，省略字段时保留网关原值。
func (p Property) Scale() float64 {
	if p.DisplayScale == nil {
		return 1
	}
	return *p.DisplayScale
}

func (p Property) History() bool { return p.StoreHistory == nil || *p.StoreHistory }

func JSONEqual(a, b json.RawMessage) bool {
	return bytes.Equal(canonical(a), canonical(b))
}

func canonical(raw json.RawMessage) []byte {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return raw
	}
	b, _ := json.Marshal(value)
	return b
}

func SameConnection(a, b Communication) bool {
	return a.Protocol == b.Protocol && JSONEqual(a.Config, b.Config)
}

func SameProperty(a, b Property) bool {
	return (a.TransformType == "float64") == (b.TransformType == "float64") &&
		a.ReportAllSamples == b.ReportAllSamples && a.PriorityReport == b.PriorityReport && JSONEqual(a.Config, b.Config)
}

type Key struct{ Device, Property string }

type Sample struct {
	DeviceID      string   `json:"deviceId"`
	PropertyID    string   `json:"propertyId"`
	Timestamp     uint64   `json:"timestamp"`
	Value         *float64 `json:"value,omitempty"`
	Code          string   `json:"code,omitempty"`
	TransformType string   `json:"transformType,omitempty"`
}

func (s Sample) Key() Key { return Key{s.DeviceID, s.PropertyID} }
func (s Sample) Valid() bool {
	return s.DeviceID != "" && s.PropertyID != "" && s.Timestamp > 0 &&
		((s.Value == nil && s.Code != "") || (s.Value != nil && s.Code == "" && Finite(*s.Value)))
}
func Finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

type State struct {
	Status    string `json:"status"`
	Timestamp uint64 `json:"timestamp"`
}
type Issue struct {
	DeviceID        string `json:"deviceId"`
	CommunicationID string `json:"communicationId"`
	State
}
type Runtime struct {
	DeviceTotal        uint32  `json:"deviceTotal"`
	ConnectionTotal    uint32  `json:"connectionTotal"`
	PropertyTotal      uint32  `json:"propertyTotal"`
	ConnectionIssues   []Issue `json:"connectionIssues"`
	CollectionDatabase string  `json:"collectionDatabase"`
}
type Snapshot struct {
	Timestamp uint64  `json:"timestamp"`
	Version   uint64  `json:"version"`
	Status    Runtime `json:"status"`
}
