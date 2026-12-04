package collection

import "github.com/juanji0369/digital-twin-platform/internal/model"

type SampleMeta struct {
	Version                          uint64
	CommunicationID, RequestID       string
	PriorityReport, ReportAllSamples bool
}

type Point struct {
	SampleMeta
	DeviceID, PropertyID, TransformType string
	Options                             model.PointOptions
}

type Result struct {
	SampleMeta
	Sample model.Sample
}

func (p Point) Result(at uint64, value float64, code string) Result {
	result := Result{
		SampleMeta: p.SampleMeta,
		Sample:     model.Sample{DeviceID: p.DeviceID, PropertyID: p.PropertyID, Timestamp: at, Code: code},
	}
	if code != "" {
		return result
	}
	kind := p.TransformType
	if kind == "" {
		kind = "float32"
	}
	// 有效范围按转换后的上报精度判断。
	if kind == "float32" {
		value = float64(float32(value))
	}
	if !model.Finite(value) {
		result.Sample.Code = "CONVERSION_ERROR"
		return result
	}
	if limits := p.Options.ValidRange; limits != nil {
		belowMin := limits.Min != nil && value < *limits.Min
		aboveMax := limits.Max != nil && value > *limits.Max
		if belowMin || aboveMax {
			result.Sample.Code = "OUT_OF_RANGE"
			return result
		}
	}
	result.Sample.Value = &value
	if kind == "float64" {
		result.Sample.TransformType = kind
	}
	return result
}
