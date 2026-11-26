package bootstrap

import (
	"context"
	"path/filepath"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/runtime"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

func newGateway(ctx context.Context, c config, tasks *scheduler.Scheduler) *runtime.Gateway {
	// 同一网关的 TCP 设备共用部署时指定的监听地址。
	tcp := drivers.NewTCP(ctx, c.tcpAddr)
	// 运行时按配置中的协议名查表创建驱动。实时上报和两类历史记录各有自己的容量。
	return runtime.New(ctx, runtime.Options{
		ID:                    c.id,
		ConfigDir:             c.configDir,
		Timeout:               c.timeout,
		Retry:                 c.retry,
		DebounceDelay:         c.debounce,
		StateCapacity:         int(c.stateQueue),
		SampleCapacity:        int(c.latest),
		HistoryCapacity:       int(c.historyQueue),
		StatusHistoryCapacity: int(c.statusQueue),
	}, tasks, map[string]drivers.Constructor{
		"TCP":        tcp.Open,
		"TCP_CLIENT": drivers.OpenTCPClient,
		"MODBUS_TCP": drivers.Modbus,
		"MQTT":       drivers.MQTT,
		"OPC_UA":     drivers.OPCUA,
	})
}

func (c config) openHistory() (*records.Store, error) {
	// 两类历史共用一个 DuckDB 文件，分别应用各自的保留天数和条数上限。
	return records.Open(filepath.Join(c.businessPath, "gateway.duckdb"), map[records.Table]records.Policy{
		records.History:       {Retention: time.Duration(c.historyDays) * 24 * time.Hour, Limit: c.historyLimit},
		records.StatusHistory: {Retention: time.Duration(c.stateDays) * 24 * time.Hour, Limit: c.stateLimit},
	})
}
