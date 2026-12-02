package configuration

import (
	"fmt"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type Plan struct {
	Protocol      string
	Device        string
	Options       model.ConnectionOptions
	Subscriptions []drivers.Point
	Requests      map[string]RequestPlan
}

type RequestPlan struct {
	Options model.RequestOptions
	Points  []drivers.Point
}

func Prepare(c model.Configuration, version uint64) (map[string]Plan, error) {
	// 先把整份配置验证并转换为按连接组织的运行计划，再由调用方接触现有驱动。
	plans := map[string]Plan{}
	devices := map[string]bool{}
	for _, device := range c.Devices {
		if device.ID == "" || devices[device.ID] || len(device.Communication) == 0 {
			return nil, fmt.Errorf("设备标识重复、缺失或通信配置为空: %q", device.ID)
		}
		devices[device.ID] = true
		// 功能标识在同一设备下唯一，即使分布在不同通信配置中也要检查。
		points := map[string]bool{}
		for _, comm := range device.Communication {
			// 连接由运行时按通信标识索引，因此跨设备也不能重复。
			if _, exists := plans[comm.ID]; exists || comm.ID == "" {
				return nil, fmt.Errorf("通信配置标识重复或缺失: %q", comm.ID)
			}
			// 先校验协议和连接参数，再把每个采集项的配置解析成驱动直接使用的字段。
			o, err := model.ValidateCommunication(comm)
			if err != nil {
				return nil, err
			}
			p := Plan{Protocol: comm.Protocol, Device: device.ID, Options: o, Requests: map[string]RequestPlan{}}
			parsePoints := func(request string, properties []model.Property) ([]drivers.Point, error) {
				var parsed []drivers.Point
				for _, property := range properties {
					if property.ID == "" || points[property.ID] {
						return nil, fmt.Errorf("功能标识重复或缺失: %q", property.ID)
					}
					points[property.ID] = true
					options, err := model.ParsePointOptions(comm.Protocol, property.Config)
					if err != nil {
						return nil, err
					}
					parsed = append(parsed, drivers.Point{
						Version:          version,
						Communication:    comm.ID,
						Request:          request,
						PriorityReport:   property.PriorityReport,
						ReportAllSamples: property.ReportAllSamples,
						Device:           device.ID,
						PropertyID:       property.ID,
						TransformType:    property.TransformType,
						Options:          options,
					})
				}
				return parsed, nil
			}
			p.Subscriptions, err = parsePoints("", comm.Subscriptions)
			if err != nil {
				return nil, err
			}
			for _, r := range comm.Requests {
				if _, exists := p.Requests[r.ID]; exists {
					return nil, fmt.Errorf("重复请求 %q", r.ID)
				}
				options, err := model.ParseRequest(comm.Protocol, r)
				if err != nil {
					return nil, err
				}
				items, err := parsePoints(r.ID, r.Properties)
				if err != nil {
					return nil, err
				}
				p.Requests[r.ID] = RequestPlan{options, items}
			}
			plans[comm.ID] = p
		}
	}
	return plans, nil
}
