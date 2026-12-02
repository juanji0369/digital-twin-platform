package bootstrap

import (
	"fmt"
	"os"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/internal/settings"
)

type config struct {
	id, token, platform, caCert, statusAddr, tcpAddr, configDir, businessPath, logDir string
	concurrency                                                                       uint64
	timeout, retry, keepalive, shutdown, debounce                                     time.Duration
}

func readSettings() (config, error) {
	c := config{
		id:           os.Getenv("GATEWAY_ID"),
		token:        os.Getenv("GATEWAY_TOKEN"),
		platform:     os.Getenv("APP_GRPC_ADDR"),
		caCert:       os.Getenv("APP_CA_CERT"),
		tcpAddr:      settings.Env("GATEWAY_TCP_ADDR", ":9101"),
		statusAddr:   settings.Env("GATEWAY_STATUS_ADDR", "127.0.0.1:9080"),
		configDir:    settings.Env("GATEWAY_CONFIG_DIR", "./data/gateway/config"),
		businessPath: settings.Env("BUSINESS_DATA_PATH", "./data/gateway/business"),
		logDir:       settings.Env("GATEWAY_LOG_DIR", "./data/gateway/logs"),
	}
	// 启动必须具备网关身份、凭据和平台地址，其余基础参数已有默认值。
	if c.id == "" || c.token == "" || c.platform == "" {
		return c, fmt.Errorf("需要 GATEWAY_ID、GATEWAY_TOKEN 和 APP_GRPC_ADDR")
	}
	limit, err := settings.Number("TASK_CONCURRENCY", 10)
	if err != nil || limit > 1024 {
		return c, fmt.Errorf("TASK_CONCURRENCY 超出允许范围")
	}
	c.concurrency = limit
	// 环境变量中的时间统一按毫秒读入，进入运行时前转成 duration。
	times := []struct {
		key      string
		dest     *time.Duration
		fallback uint64
	}{
		{"GATEWAY_REQUEST_TIMEOUT_MS", &c.timeout, 3000},
		{"GATEWAY_RETRY_MS", &c.retry, 1000},
		{"GATEWAY_KEEPALIVE_MS", &c.keepalive, 30000},
		{"GATEWAY_SHUTDOWN_MS", &c.shutdown, 10000},
		{"GATEWAY_STATE_DEBOUNCE_MS", &c.debounce, 500},
	}
	for _, t := range times {
		v, err := settings.Millis(t.key, t.fallback)
		if err != nil {
			return c, err
		}
		*t.dest = v
	}
	return c, nil
}
