package wire

import (
	"encoding/json"
	"fmt"
	"sort"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

func Communication(c model.Communication, properties []*pb.PropertyConfig) *pb.CommunicationConfig {
	return &pb.CommunicationConfig{Id: c.ID, Protocol: pb.Protocol(pb.Protocol_value[c.Protocol]), ConfigJson: string(c.Config), Properties: properties}
}

func Property(p model.Property) *pb.PropertyConfig {
	kind := pb.TransformType_FLOAT32
	if p.TransformType == "float64" {
		kind = pb.TransformType_FLOAT64
	}
	return &pb.PropertyConfig{Id: p.ID, SamplingInterval: p.SamplingInterval, TransformType: kind, StoreHistory: p.StoreHistory, ConfigJson: string(p.Config)}
}

// ApplyConfig 以更新对象与 ignore 的并集重建完整配置，功能迁移以设备为边界。
func ApplyConfig(old model.Configuration, version uint64, response *pb.ConfigResp) (model.Configuration, error) {
	if response == nil || version != response.BaseVersion || response.ReportInterval == 0 {
		return old, fmt.Errorf("配置响应与当前版本不匹配")
	}
	next := model.Configuration{GatewayID: old.GatewayID, ReportInterval: response.ReportInterval, Devices: []model.Device{}}
	previous := map[string]model.Device{}
	for _, d := range old.Devices {
		previous[d.ID] = d
	}
	if version > response.Version {
		previous = map[string]model.Device{}
	}
	for _, id := range response.Ignore {
		d, ok := previous[id]
		if !ok {
			return old, fmt.Errorf("本地缺少忽略设备 %q", id)
		}
		next.Devices = append(next.Devices, d)
	}
	for _, update := range response.Devices {
		if update.GatewayId != old.GatewayID {
			return old, fmt.Errorf("同步设备归属错误")
		}
		device := model.Device{ID: update.Id, GatewayID: update.GatewayId, Communication: []model.Communication{}}
		keep := map[string]bool{}
		for _, id := range update.Ignore {
			keep[id] = true
		}
		groups := map[string]model.Communication{}
		for _, c := range previous[update.Id].Communication {
			preserved := []model.Property{}
			for _, p := range c.Properties {
				if keep[p.ID] {
					preserved = append(preserved, p)
					delete(keep, p.ID)
				}
			}
			if len(preserved) > 0 {
				c.Properties = preserved
				groups[c.ID] = c
			}
		}
		if len(keep) > 0 {
			return old, fmt.Errorf("本地缺少忽略功能")
		}
		for _, c := range update.Communication {
			group := groups[c.Id]
			group.ID = c.Id
			group.Protocol = c.Protocol.String()
			group.Config = json.RawMessage(c.ConfigJson)
			for _, p := range c.Properties {
				kind := "float32"
				if p.TransformType == pb.TransformType_FLOAT64 {
					kind = "float64"
				}
				group.Properties = append(group.Properties, model.Property{ID: p.Id, SamplingInterval: p.SamplingInterval, TransformType: kind, StoreHistory: p.StoreHistory, Config: json.RawMessage(p.ConfigJson)})
			}
			groups[c.Id] = group
		}
		for _, group := range groups {
			sort.Slice(group.Properties, func(i, j int) bool { return group.Properties[i].ID < group.Properties[j].ID })
			device.Communication = append(device.Communication, group)
		}
		sort.Slice(device.Communication, func(i, j int) bool { return device.Communication[i].ID < device.Communication[j].ID })
		next.Devices = append(next.Devices, device)
	}
	sort.Slice(next.Devices, func(i, j int) bool { return next.Devices[i].ID < next.Devices[j].ID })
	return next, nil
}
