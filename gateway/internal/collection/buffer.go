package collection

import (
	"sort"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"google.golang.org/protobuf/proto"
)

// 每份切片只收集一个配置版本；任务内按功能和可选的毫秒定位可覆盖的样点。
type sampleKey struct {
	device, communication, request, property string
	at                                       uint64
}
type pendingVersion struct {
	samples   []model.Sample
	positions map[sampleKey]int
}
type Buffer map[uint64]*pendingVersion

func (b Buffer) Add(r drivers.Result) {
	group := b[r.Version]
	if group == nil {
		group = &pendingVersion{positions: make(map[sampleKey]int)}
		b[r.Version] = group
	}
	key := sampleKey{device: r.Sample.DeviceID, communication: r.Communication, request: r.Request, property: r.Sample.PropertyID}
	if r.ReportAll {
		key.at = r.Sample.Timestamp
	}
	if i, ok := group.positions[key]; ok {
		if group.samples[i].Timestamp <= r.Sample.Timestamp {
			group.samples[i] = r.Sample
		}
		return
	}
	group.positions[key] = len(group.samples)
	group.samples = append(group.samples, r.Sample)
}
func reportSample(v model.Sample) *pb.ReportSample {
	p := &pb.ReportSample{PropertyId: v.PropertyID, Timestamp: &v.Timestamp}
	switch {
	case v.Code != "":
		p.Result = &pb.ReportSample_Code{Code: v.Code}
	case v.TransformType == "float64":
		p.Result = &pb.ReportSample_ValueFloat64{ValueFloat64: *v.Value}
	default:
		p.Result = &pb.ReportSample_Value{Value: float32(*v.Value)}
	}
	return p
}
func (b Buffer) Reports(at uint64) []*pb.CollectionReportReq {
	var out []*pb.CollectionReportReq
	for version, group := range b {
		var r *pb.CollectionReportReq
		var groups map[string]*pb.DeviceSamples
		size := 0
		for _, v := range group.samples {
			p := reportSample(v)
			// 计入设备分组和长度前缀，为重点流的批次标识留出余量，确保可原样降级或补传。
			cost := proto.Size(p) + len(v.DeviceID) + 22
			if r == nil || size+cost > 32<<20-128 {
				r = &pb.CollectionReportReq{Timestamp: at, Version: version}
				out = append(out, r)
				groups = make(map[string]*pb.DeviceSamples)
				size = 0
			}
			g := groups[v.DeviceID]
			if g == nil {
				g = &pb.DeviceSamples{DeviceId: v.DeviceID}
				groups[v.DeviceID] = g
				r.Devices = append(r.Devices, g)
			}
			g.Samples = append(g.Samples, p)
			size += cost
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out
}
