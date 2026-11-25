package model

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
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
	ID         string          `json:"id"`
	Protocol   string          `json:"protocol"`
	Config     json.RawMessage `json:"config"`
	Properties []Property      `json:"properties"`
}

type Property struct {
	ID               string          `json:"id"`
	Remark           string          `json:"remark,omitempty"`
	DisplayScale     *float64        `json:"displayScale,omitempty"`
	Unit             string          `json:"unit,omitempty"`
	SamplingInterval *uint32         `json:"samplingInterval,omitempty"`
	TransformType    string          `json:"transformType,omitempty"`
	StoreHistory     *bool           `json:"storeHistory,omitempty"`
	Config           json.RawMessage `json:"config"`
}

// Scale 返回按 float32 精度保存的展示乘数，省略字段时保留网关原值。
func (p Property) Scale() float64 {
	if p.DisplayScale == nil {
		return 1
	}
	return float64(float32(*p.DisplayScale))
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
	aInterval, bInterval := uint32(0), uint32(0)
	if a.SamplingInterval != nil {
		aInterval = *a.SamplingInterval
	}
	if b.SamplingInterval != nil {
		bInterval = *b.SamplingInterval
	}
	return aInterval == bInterval && (a.TransformType == "float64") == (b.TransformType == "float64") &&
		a.History() == b.History() && JSONEqual(a.Config, b.Config)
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
type Storage struct {
	Log        State `json:"logFile"`
	Config     State `json:"configDatabase"`
	Collection State `json:"collectionDatabase"`
}
type Runtime struct {
	DeviceTotal      uint32  `json:"deviceTotal"`
	ConnectionTotal  uint32  `json:"connectionTotal"`
	PropertyTotal    uint32  `json:"propertyTotal"`
	ConnectionIssues []Issue `json:"connectionIssues"`
	Storage          Storage `json:"storage"`
}
type Snapshot struct {
	Timestamp uint64  `json:"timestamp"`
	Version   uint64  `json:"version"`
	Status    Runtime `json:"status"`
}
