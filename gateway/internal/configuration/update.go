package configuration

import (
	"errors"
	"fmt"

	pb "github.com/juanji0369/digital-twin-platform/api/gatewayrpc"
	"github.com/juanji0369/digital-twin-platform/internal/model"
	"github.com/juanji0369/digital-twin-platform/internal/wire"
)

// ErrBaseline signals that the client must fetch a full response.
var ErrBaseline = errors.New("缺少匹配的本地配置基线")

// Merge reads the persisted baseline only when an update retains existing objects.
func Merge(dir, id string, update *pb.ConfigResp) (model.Configuration, error) {
	base := Empty(id)
	if update == nil || update.ReportInterval == 0 {
		return base, ErrInvalid
	}
	for _, device := range update.Devices {
		if device == nil || device.GetGatewayId() != id {
			return base, errors.New("同步设备归属错误")
		}
	}
	if retainsObjects(update) {
		cfg, version, err := Load(dir, id)
		if err != nil {
			return base, fmt.Errorf("%w: %w", ErrBaseline, err)
		}
		if version != update.BaseVersion || version == 0 {
			return base, fmt.Errorf("%w: 需要版本 %d，读取版本 %d", ErrBaseline, update.BaseVersion, version)
		}
		merged, err := wire.ApplyConfig(cfg, version, update)
		// 归属与版本已校验，此处合并失败表示缺少某一层的保留对象。
		if err != nil {
			return base, fmt.Errorf("%w: %w", ErrBaseline, err)
		}
		return merged, nil
	}
	return wire.ApplyConfig(base, update.BaseVersion, update)
}

func retainsObjects(update *pb.ConfigResp) bool {
	if len(update.Ignore) > 0 {
		return true
	}
	for _, d := range update.Devices {
		if len(d.GetIgnoreCommunicationIds()) > 0 {
			return true
		}
		for _, c := range d.GetCommunication() {
			if len(c.GetIgnoreRequestIds())+len(c.GetIgnoreSubscriptionIds()) > 0 {
				return true
			}
		}
	}
	return false
}
