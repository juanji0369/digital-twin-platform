package drivers

import (
	"encoding/binary"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type Point struct {
	Version  uint64
	Device   string
	Property model.Property
	Options  model.PointOptions
}

type Result struct {
	Version   uint64
	Sample    model.Sample
	Store     bool
	Precision string
}

func (p Point) Result(at uint64, value float64, code string) Result {
	kind := p.Property.TransformType
	if kind == "" {
		kind = "float32"
	}
	if code == "" {
		if kind == "float32" {
			value = float64(float32(value))
		}
		if !model.Finite(value) {
			code = "CONVERSION_ERROR"
		}
		if r := p.Options.ValidRange; code == "" && r != nil && (r.Min != nil && value < *r.Min || r.Max != nil && value > *r.Max) {
			code = "OUT_OF_RANGE"
		}
	}
	s := model.Sample{DeviceID: p.Device, PropertyID: p.Property.ID, Timestamp: at, Code: code}
	if code == "" {
		s.Value = &value
		if kind == "float64" {
			s.TransformType = kind
		}
	}
	return Result{Version: p.Version, Sample: s, Store: p.Property.History(), Precision: kind}
}

func (p Point) Field(payload []byte) (float64, string) {
	o := p.Options
	if o.ByteFrom == nil || o.ByteTo == nil || int(*o.ByteTo) > len(payload) {
		return 0, "DECODE_ERROR"
	}
	raw := payload[*o.ByteFrom:*o.ByteTo]
	if o.DataType == "text" {
		if !utf8.Valid(raw) {
			return 0, "DECODE_ERROR"
		}
		v, e := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
		if e != nil {
			return 0, "DECODE_ERROR"
		}
		return v, ""
	}
	return decode(raw, o.DataType, o.ByteOrder)
}

func decode(raw []byte, kind, order string) (float64, string) {
	size := model.Size(kind)
	if len(raw) != size || !model.ValidOrder(size, order) {
		return 0, "DECODE_ERROR"
	}
	var sorted [8]byte
	for i := range size {
		sorted[int(order[i]-'A')] = raw[i]
	}
	switch kind {
	case "uint16":
		return float64(binary.BigEndian.Uint16(sorted[:])), ""
	case "int16":
		return float64(int16(binary.BigEndian.Uint16(sorted[:]))), ""
	case "uint32":
		return float64(binary.BigEndian.Uint32(sorted[:])), ""
	case "int32":
		return float64(int32(binary.BigEndian.Uint32(sorted[:]))), ""
	case "float32":
		return float64(math.Float32frombits(binary.BigEndian.Uint32(sorted[:]))), ""
	case "uint64":
		return float64(binary.BigEndian.Uint64(sorted[:])), ""
	case "int64":
		return float64(int64(binary.BigEndian.Uint64(sorted[:]))), ""
	case "float64":
		return math.Float64frombits(binary.BigEndian.Uint64(sorted[:])), ""
	}
	return 0, "DECODE_ERROR"
}

func number(raw any) (float64, bool) {
	switch v := raw.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int8:
		return float64(v), true
	case int16:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint:
		return float64(v), true
	case uint8:
		return float64(v), true
	case uint16:
		return float64(v), true
	case uint32:
		return float64(v), true
	case uint64:
		return float64(v), true
	}
	return 0, false
}
