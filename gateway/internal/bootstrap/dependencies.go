package bootstrap

import (
	"context"

	"github.com/juanji0369/digital-twin-platform/gateway/internal/drivers"
	"github.com/juanji0369/digital-twin-platform/gateway/internal/runtime"
	"github.com/juanji0369/digital-twin-platform/gateway/internal/scheduler"
)

func newGateway(ctx context.Context, c config, tasks *scheduler.Scheduler) *runtime.Gateway {
	// 同一网关的 TCP 设备共用部署时指定的监听地址。
	tcp := drivers.NewTCPServer(ctx, c.tcpAddr)
	// 运行时按配置中的协议名查表创建驱动。实时上报和两类历史记录各有自己的容量。
	return runtime.New(ctx, runtime.Options{
		ID:        c.id,
		ConfigDir: c.configDir, BusinessDir: c.businessPath,
		Retry:         c.retry,
		DebounceDelay: c.debounce,
	}, tasks, map[string]drivers.Constructor{
		"TCP":        tcp.Open,
		"TCP_CLIENT": drivers.OpenTCPClient,
		"MODBUS_TCP": drivers.Modbus,
		"MQTT":       drivers.MQTT,
		"OPC_UA":     drivers.OPCUA,
	})
}
