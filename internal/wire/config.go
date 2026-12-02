package wire

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

func Properties(points []model.Property) []*pb.PropertyConfig {
	var out []*pb.PropertyConfig
	for _, p := range points {
		kind := pb.TransformType_FLOAT32
		if p.TransformType == "float64" {
			kind = pb.TransformType_FLOAT64
		}
		out = append(out, &pb.PropertyConfig{Id: p.ID, TransformType: kind, PriorityReport: &p.PriorityReport, ReportAllSamples: &p.ReportAllSamples, ConfigJson: string(p.Config)})
	}
	return out
}

func decodeProperties(points []*pb.PropertyConfig) []model.Property {
	var out []model.Property
	for _, p := range points {
		kind := "float32"
		if p.GetTransformType() == pb.TransformType_FLOAT64 {
			kind = "float64"
		}
		item := model.Property{ID: p.GetId(), TransformType: kind, Config: json.RawMessage(p.GetConfigJson())}
		item.ReportAllSamples = p.GetReportAllSamples()
		item.PriorityReport = p.GetPriorityReport()
		out = append(out, item)
	}
	return out
}

// 每层只保留响应点名的本地对象，未列入更新和保留清单的对象随本次配置移除。
func mergeObjects[T any](previous, updates []T, keep []string, id func(T) string) ([]T, error) {
	byID := map[string]T{}
	for _, v := range previous {
		byID[id(v)] = v
	}
	out := slices.Clone(updates)
	for _, k := range keep {
		v, ok := byID[k]
		if !ok {
			return nil, fmt.Errorf("本地缺少保留对象 %q", k)
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b T) int { return cmp.Compare(id(a), id(b)) })
	return out, nil
}
func ApplyConfig(old model.Configuration, version uint64, response *pb.ConfigResp) (model.Configuration, error) {
	if response == nil || version != response.BaseVersion || response.ReportInterval == 0 {
		return old, fmt.Errorf("配置响应与当前版本不匹配")
	}
	next := model.Configuration{GatewayID: old.GatewayID, ReportInterval: response.ReportInterval}
	deviceID := func(d model.Device) string { return d.ID }
	commID := func(c model.Communication) string { return c.ID }
	reqID := func(r model.CollectionRequest) string { return r.ID }
	propID := func(p model.Property) string { return p.ID }
	devices := map[string]model.Device{}
	for _, d := range old.Devices {
		devices[d.ID] = d
	}
	for _, u := range response.Devices {
		if u.GetGatewayId() != old.GatewayID {
			return old, fmt.Errorf("同步设备归属错误")
		}
		d := model.Device{ID: u.Id, GatewayID: u.GatewayId}
		previous := devices[u.Id]
		comms := map[string]model.Communication{}
		for _, c := range previous.Communication {
			comms[c.ID] = c
		}
		for _, update := range u.Communication {
			c := model.Communication{ID: update.GetId(), Protocol: update.GetProtocol().String(), Config: json.RawMessage(update.GetConfigJson())}
			for _, r := range update.GetRequests() {
				c.Requests = append(c.Requests, model.CollectionRequest{ID: r.GetId(), SamplingInterval: r.GetSamplingInterval(), Config: json.RawMessage(r.GetConfigJson()), Properties: decodeProperties(r.GetProperties())})
			}
			var err error
			c.Requests, err = mergeObjects(comms[c.ID].Requests, c.Requests, update.GetIgnoreRequestIds(), reqID)
			if err != nil {
				return old, err
			}
			c.Subscriptions, err = mergeObjects(comms[c.ID].Subscriptions, decodeProperties(update.GetSubscriptions()), update.GetIgnoreSubscriptionIds(), propID)
			if err != nil {
				return old, err
			}
			d.Communication = append(d.Communication, c)
		}
		var err error
		d.Communication, err = mergeObjects(previous.Communication, d.Communication, u.IgnoreCommunicationIds, commID)
		if err != nil {
			return old, err
		}
		next.Devices = append(next.Devices, d)
	}
	var err error
	next.Devices, err = mergeObjects(old.Devices, next.Devices, response.Ignore, deviceID)
	if err != nil {
		return old, err
	}
	return next, nil
}
