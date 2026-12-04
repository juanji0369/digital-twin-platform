package domain

import "github.com/juanji0369/digital-twin-platform/internal/model"

type Delta struct {
	BaseVersion    uint64
	Version        uint64
	ReportInterval uint32
	Ignore         []string
	Devices        []DeviceDelta
}

type DeviceDelta struct {
	ID                     string
	GatewayID              string
	IgnoreCommunicationIDs []string
	Communication          []CommunicationDelta
}

type CommunicationDelta struct {
	model.Communication
	IgnoreRequestIDs, IgnoreSubscriptionIDs []string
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
			if !full && objectsByID.Communications[channel.ID].Version <= base {
				update.IgnoreCommunicationIDs = append(update.IgnoreCommunicationIDs, channel.ID)
				continue
			}
			changed := CommunicationDelta{Communication: channel}
			changed.Requests = nil
			changed.Subscriptions = nil
			for _, r := range channel.Requests {
				if !full && objectsByID.Requests[RequestKey{channel.ID, r.ID}].Version <= base {
					changed.IgnoreRequestIDs = append(changed.IgnoreRequestIDs, r.ID)
				} else {
					changed.Requests = append(changed.Requests, r)
				}
			}
			for _, p := range channel.Subscriptions {
				if !full && objectsByID.Properties[model.Key{Device: device.ID, Property: p.ID}].Version <= base {
					changed.IgnoreSubscriptionIDs = append(changed.IgnoreSubscriptionIDs, p.ID)
				} else {
					changed.Subscriptions = append(changed.Subscriptions, p)
				}
			}
			update.Communication = append(update.Communication, changed)
		}
		out.Devices = append(out.Devices, update)
	}
	return out
}
