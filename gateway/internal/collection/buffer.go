package collection

import (
	"cmp"
	"slices"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/internal/batch"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"google.golang.org/protobuf/proto"
)

// 接收侧按版本和任务定位可覆盖的样点。交换后，发送侧独立按版本和设备组包。
type sampleKey struct {
	version, timestamp                       uint64
	device, communication, request, property string
}
type Buffer struct {
	items     batch.Buffer[drivers.Result]
	positions map[sampleKey]int
}

func (b *Buffer) Add(r drivers.Result) {
	if b.positions == nil {
		b.positions = make(map[sampleKey]int)
	}
	key := sampleKey{version: r.Version, device: r.Sample.DeviceID, communication: r.Communication, request: r.Request, property: r.Sample.PropertyID}
	if r.ReportAllSamples {
		key.timestamp = r.Sample.Timestamp
	}
	items := b.items.Pending()
	if i, ok := b.positions[key]; ok {
		if items[i].Sample.Timestamp <= r.Sample.Timestamp {
			items[i] = r
		}
		return
	}
	b.positions[key] = len(items)
	b.items.Append(r)
}
func (b *Buffer) HasSamples() bool { return len(b.positions) != 0 }
func (b *Buffer) Swap() []drivers.Result {
	clear(b.positions)
	return b.items.Swap()
}
func (b *Buffer) Release() { b.items.Release() }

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
func Reports(items []drivers.Result, at uint64) []*pb.CollectionReportReq {
	var out []*pb.CollectionReportReq
	slices.SortStableFunc(items, func(a, b drivers.Result) int { return cmp.Compare(a.Version, b.Version) })
	var r *pb.CollectionReportReq
	var groups map[string]*pb.DeviceSamples
	size := 0
	for _, result := range items {
		v := result.Sample
		p := reportSample(v)
		// 计入设备分组和长度前缀，为重点流的批次标识留出余量，确保可原样降级或补传。
		cost := proto.Size(p) + len(v.DeviceID) + 22
		if r == nil || r.Version != result.Version || size+cost > 32<<20-128 {
			r = &pb.CollectionReportReq{Timestamp: at, Version: result.Version}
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
	return out
}
