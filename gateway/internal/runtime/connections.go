package runtime

import (
	"context"
	"fmt"
	"slices"

	pb "github.com/juanji0369/digital-twin-platform/api/gatewayrpc"
	"github.com/juanji0369/digital-twin-platform/gateway/internal/collection"
	"github.com/juanji0369/digital-twin-platform/gateway/internal/configuration"
	"github.com/juanji0369/digital-twin-platform/gateway/internal/drivers"
	"github.com/juanji0369/digital-twin-platform/internal/model"
)

type connection struct {
	driver        drivers.Driver
	ctx           context.Context
	cancel        context.CancelFunc
	Protocol      string
	DeviceID      string
	Options       model.ConnectionOptions
	Subscriptions []collection.Point
	Requests      map[string]pollRequest
}

type pollRequest struct {
	Options model.RequestOptions
	Points  []collection.Point
}

// prepareConnections validates the prospective configuration before touching live drivers.
func (g *Gateway) prepareConnections(c model.Configuration, version uint64, update *pb.ConfigResp) (map[string]*connection, error) {
	// 先把整份配置验证并转换为按连接组织的运行计划，再由调用方接触现有驱动。
	connections := map[string]*connection{}
	devices := map[string]bool{}
	updated := make(map[string]*pb.CommunicationConfig)
	for _, device := range update.GetDevices() {
		for _, comm := range device.GetCommunication() {
			updated[comm.GetId()] = comm
		}
	}

	for _, device := range c.Devices {
		if device.ID == "" || devices[device.ID] || len(device.Communication) == 0 {
			return nil, fmt.Errorf("设备标识重复、缺失或通信配置为空: %q", device.ID)
		}
		devices[device.ID] = true
		// 功能标识在同一设备下唯一，即使分布在不同通信配置中也要检查。
		points := map[string]bool{}
		for _, comm := range device.Communication {
			// 连接由运行时按通信标识索引，因此跨设备也不能重复。
			if _, exists := connections[comm.ID]; exists || comm.ID == "" {
				return nil, fmt.Errorf("通信配置标识重复或缺失: %q", comm.ID)
			}
			changes := updated[comm.ID]
			retainConnection := update != nil && changes == nil
			next, err := prepareConnection(device.ID, comm, version, g.connections[comm.ID], changes, retainConnection)
			if err != nil {
				return nil, err
			}
			if err := next.registerPointIDs(points); err != nil {
				return nil, err
			}
			connections[comm.ID] = next
		}
	}
	return connections, nil
}

func prepareConnection(deviceID string, comm model.Communication, version uint64, previous *connection, changes *pb.CommunicationConfig, retainConnection bool) (*connection, error) {
	// 先校验协议和连接参数，再把每个采集项的配置解析成驱动直接使用的字段。
	o, err := model.ValidateCommunication(comm)
	if err != nil {
		return nil, err
	}
	keptRequests := retainedIDs(changes.GetIgnoreRequestIds())
	keptSubscriptions := retainedIDs(changes.GetIgnoreSubscriptionIds())
	needsBaseline := retainConnection || len(keptRequests)+len(keptSubscriptions) > 0
	if needsBaseline && (previous == nil || previous.DeviceID != deviceID || previous.Protocol != comm.Protocol) {
		return nil, fmt.Errorf("%w: 缺少运行连接 %q", configuration.ErrBaseline, comm.ID)
	}
	p := &connection{Protocol: comm.Protocol, DeviceID: deviceID, Options: o, Requests: map[string]pollRequest{}}
	if retainConnection {
		p.Options = previous.Options
	}
	var previousPoints map[string]collection.Point
	if retainConnection || len(keptSubscriptions) > 0 {
		previousPoints = make(map[string]collection.Point, len(previous.Subscriptions))
		for _, point := range previous.Subscriptions {
			previousPoints[point.PropertyID] = point
		}
	}
	for _, property := range comm.Subscriptions {
		var point collection.Point
		if retainConnection || keptSubscriptions[property.ID] {
			var ok bool
			point, ok = previousPoints[property.ID]
			if !ok {
				return nil, fmt.Errorf("%w: 缺少运行订阅 %q", configuration.ErrBaseline, property.ID)
			}
			point.Version = version
		} else {
			point, err = configuration.ParsePoint(deviceID, comm, "", version, property)
			if err != nil {
				return nil, err
			}
		}
		p.Subscriptions = append(p.Subscriptions, point)
	}
	for _, r := range comm.Requests {
		if _, exists := p.Requests[r.ID]; exists {
			return nil, fmt.Errorf("重复请求 %q", r.ID)
		}
		if retainConnection || keptRequests[r.ID] {
			request, ok := previous.Requests[r.ID]
			if !ok {
				return nil, fmt.Errorf("%w: 缺少运行请求 %q", configuration.ErrBaseline, r.ID)
			}
			request.Points = slices.Clone(request.Points)
			for i := range request.Points {
				request.Points[i].Version = version
			}
			p.Requests[r.ID] = request
			continue
		}
		request, err := parseRequest(deviceID, comm, r, version)
		if err != nil {
			return nil, err
		}
		p.Requests[r.ID] = request
	}
	return p, nil
}

func parseRequest(deviceID string, comm model.Communication, r model.CollectionRequest, version uint64) (pollRequest, error) {
	options, err := model.ParseRequest(comm.Protocol, r)
	if err != nil {
		return pollRequest{}, err
	}
	request := pollRequest{Options: options}
	for _, property := range r.Properties {
		point, err := configuration.ParsePoint(deviceID, comm, r.ID, version, property)
		if err != nil {
			return pollRequest{}, err
		}
		request.Points = append(request.Points, point)
	}
	return request, nil
}

func (p *connection) registerPointIDs(points map[string]bool) error {
	check := func(items []collection.Point) error {
		for _, point := range items {
			if point.PropertyID == "" || points[point.PropertyID] {
				return fmt.Errorf("功能标识重复或缺失: %q", point.PropertyID)
			}
			points[point.PropertyID] = true
		}
		return nil
	}
	if err := check(p.Subscriptions); err != nil {
		return err
	}
	for _, request := range p.Requests {
		if err := check(request.Points); err != nil {
			return err
		}
	}
	return nil
}

func retainedIDs(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}
