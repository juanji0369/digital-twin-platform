package grpcapi

import (
	pb "github.com/juanji0369/digital-twin-platform/api/gatewayrpc"
	"github.com/juanji0369/digital-twin-platform/app/internal/configuration/domain"
	"github.com/juanji0369/digital-twin-platform/internal/model"
	"github.com/juanji0369/digital-twin-platform/internal/wire"
)

func configResponse(delta domain.Delta) *pb.ConfigResp {
	out := &pb.ConfigResp{
		Timestamp: model.Now(), BaseVersion: delta.BaseVersion, Version: delta.Version,
		ReportInterval: delta.ReportInterval, Ignore: delta.Ignore,
	}
	// 转换需要下发的设备及功能，同时传递 Ignore，供网关保留对应的本地配置。
	for _, d := range delta.Devices {
		device := &pb.DeviceConfig{Id: d.ID, GatewayId: d.GatewayID, IgnoreCommunicationIds: d.IgnoreCommunicationIDs}
		for _, channel := range d.Communication {
			group := &pb.CommunicationConfig{Id: channel.ID, Protocol: pb.Protocol(pb.Protocol_value[channel.Protocol]), ConfigJson: string(channel.Config), Subscriptions: wire.Properties(channel.Subscriptions), IgnoreRequestIds: channel.IgnoreRequestIDs, IgnoreSubscriptionIds: channel.IgnoreSubscriptionIDs}
			for _, r := range channel.Requests {
				group.Requests = append(group.Requests, &pb.CollectionRequestConfig{Id: r.ID, SamplingInterval: r.SamplingInterval, ConfigJson: string(r.Config), Properties: wire.Properties(r.Properties)})
			}
			device.Communication = append(device.Communication, group)
		}
		out.Devices = append(out.Devices, device)
	}
	return out
}
