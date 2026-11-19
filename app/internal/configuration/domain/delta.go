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

func PublishedDelta(base uint64, view View, index Index) Delta {
	out := Delta{BaseVersion: base, Version: view.Version, ReportInterval: view.Config.ReportInterval}
	full := base == 0 || base > view.Version
	for _, device := range view.Config.Devices {
		if !full && index.Devices[device.ID].Version <= base {
			out.Ignore = append(out.Ignore, device.ID)
			continue
		}
		update := DeviceDelta{ID: device.ID, GatewayID: device.GatewayID}
		for _, channel := range device.Communication {
			changed := channel
			changed.Properties = nil
			for _, point := range channel.Properties {
				if !full && index.Properties[model.Key{Device: device.ID, Property: point.ID}].Version <= base {
					update.Ignore = append(update.Ignore, point.ID)
				} else {
					changed.Properties = append(changed.Properties, point)
				}
			}
			if len(changed.Properties) > 0 {
				update.Communication = append(update.Communication, changed)
			}
		}
		out.Devices = append(out.Devices, update)
	}
	return out
}
