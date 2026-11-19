package connectivity

import (
	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
)

func ConfigResponse(base uint64, view domain.View, index domain.Index) *pb.ConfigResp {
	out := &pb.ConfigResp{Timestamp: model.Now(), BaseVersion: base, Version: view.Version, ReportInterval: view.Config.ReportInterval}
	full := base == 0 || base > view.Version
	for _, d := range view.Config.Devices {
		if !full && index.Devices[d.ID].Version <= base {
			out.Ignore = append(out.Ignore, d.ID)
			continue
		}
		device := &pb.DeviceConfig{Id: d.ID, GatewayId: d.GatewayID}
		for _, c := range d.Communication {
			var points []*pb.PropertyConfig
			for _, p := range c.Properties {
				if !full && index.Properties[model.Key{Device: d.ID, Property: p.ID}].Version <= base {
					device.Ignore = append(device.Ignore, p.ID)
				} else {
					points = append(points, wire.Property(p))
				}
			}
			if len(points) > 0 {
				device.Communication = append(device.Communication, wire.Communication(c, points))
			}
		}
		out.Devices = append(out.Devices, device)
	}
	return out
}
