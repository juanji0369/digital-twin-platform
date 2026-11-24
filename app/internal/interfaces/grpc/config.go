package grpcapi

import (
	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
)

func configResponse(delta domain.Delta) *pb.ConfigResp {
	out := &pb.ConfigResp{
		Timestamp: model.Now(), BaseVersion: delta.BaseVersion, Version: delta.Version,
		ReportInterval: delta.ReportInterval, Ignore: delta.Ignore,
	}
	// 转换需要下发的设备及功能，同时传递 Ignore，供网关保留对应的本地配置。
	for _, d := range delta.Devices {
		device := &pb.DeviceConfig{Id: d.ID, GatewayId: d.GatewayID, Ignore: d.Ignore}
		for _, channel := range d.Communication {
			points := make([]*pb.PropertyConfig, 0, len(channel.Properties))
			for _, point := range channel.Properties {
				points = append(points, wire.Property(point))
			}
			device.Communication = append(device.Communication, wire.Communication(channel, points))
		}
		out.Devices = append(out.Devices, device)
	}
	return out
}
