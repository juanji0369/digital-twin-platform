package domain

import "github.com/yuzhiyi520/digital-twin-platform/internal/model"

type Delta struct {
	BaseVersion    uint64
	Version        uint64
	ReportInterval uint32
	Ignore         []string
	Devices        []DeviceDelta
}

type DeviceDelta struct {
	ID            string
	GatewayID     string
	Ignore        []string
	Communication []model.Communication
}

func PublishedDelta(base uint64, view View, objectsByID ConfigurationObjectsByID) Delta {
	out := Delta{BaseVersion: base, Version: view.Version, ReportInterval: view.Config.ReportInterval}
	// 版本为 0 或高于平台版本时，网关无法用本地配置拼出增量，按全量配置下发。
	full := base == 0 || base > view.Version
	for _, device := range view.Config.Devices {
		if !full && objectsByID.Devices[device.ID].Version <= base {
			// 设备自网关上次同步后没有变化，发回 ID 即可让网关保留整台设备的配置。
			out.Ignore = append(out.Ignore, device.ID)
			continue
		}
		update := DeviceDelta{ID: device.ID, GatewayID: device.GatewayID}
		for _, channel := range device.Communication {
			changed := channel
			changed.Properties = nil
			for _, point := range channel.Properties {
				if !full && objectsByID.Properties[model.Key{Device: device.ID, Property: point.ID}].Version <= base {
					// 设备内可以只更新部分功能。这里列出可继续使用本地配置的功能 ID。
					update.Ignore = append(update.Ignore, point.ID)
				} else {
					changed.Properties = append(changed.Properties, point)
				}
			}
			// 只有含变更功能的通信配置才发送参数，沿用的功能已记录在 Ignore 中。
			if len(changed.Properties) > 0 {
				update.Communication = append(update.Communication, changed)
			}
		}
		out.Devices = append(out.Devices, update)
	}
	return out
}
