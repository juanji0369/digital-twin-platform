package configuration

import (
	"fmt"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type Plan struct {
	Config  model.Communication
	Device  string
	Options model.ConnectionOptions
	Points  []drivers.Point
}

func Prepare(c model.Configuration) (map[string]Plan, error) {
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
			p := Plan{Config: comm, Device: device.ID, Options: o}
			for _, property := range comm.Properties {
				if property.ID == "" || points[property.ID] {
					return nil, fmt.Errorf("功能标识重复或缺失: %q", property.ID)
				}
				points[property.ID] = true
				point, err := model.DecodeOptions[model.PointOptions](property.Config)
				if err != nil {
					return nil, err
				}
				p.Points = append(p.Points, drivers.Point{Device: device.ID, Property: property, Options: point})
			}
			plans[comm.ID] = p
		}
	}
	return plans, nil
}
