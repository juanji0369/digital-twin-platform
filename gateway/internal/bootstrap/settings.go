package bootstrap

import (
	"fmt"
	"os"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/internal/settings"
)

type config struct {
	id, token, platform, caCert, statusAddr, tcpAddr, configDir, businessPath, logDir string
	concurrency, historyQueue, statusQueue, stateQueue, latest                        uint64
	historyDays, stateDays, historyLimit, stateLimit                                  uint64
	timeout, retry, keepalive, shutdown, debounce, archiveEvery, archiveAge           time.Duration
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
	// 对队列容量、并发数和保留策略设置上限，避免非法值进入运行时。
	numbers := []struct {
		key           string
		dest          *uint64
		fallback, max uint64
	}{
		{"TASK_CONCURRENCY", &c.concurrency, 10, 1024},
		{"HISTORY_QUEUE_CAPACITY", &c.historyQueue, 4096, 1000000},
		{"STATUS_HISTORY_QUEUE_CAPACITY", &c.statusQueue, 128, 1000000},
		{"STATE_QUEUE_CAPACITY", &c.stateQueue, 32, 1000000},
		{"COLLECTION_CAPACITY", &c.latest, 4096, 1000000},
		{"HISTORY_RETENTION_DAYS", &c.historyDays, 7, 36500},
		{"STATUS_RETENTION_DAYS", &c.stateDays, 7, 36500},
		{"HISTORY_RECORD_LIMIT", &c.historyLimit, 10000000, 4294967295},
		{"STATUS_RECORD_LIMIT", &c.stateLimit, 1000000, 4294967295},
	}
	// 每项参数在表中绑定了目标字段，校验成功后通过指针写回同一份启动配置。
	for _, n := range numbers {
		v, err := settings.Number(n.key, n.fallback)
		if err != nil || v > n.max {
			return c, fmt.Errorf("%s 超出允许范围", n.key)
		}
		*n.dest = v
	}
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
		{"GATEWAY_ARCHIVE_INTERVAL_MS", &c.archiveEvery, 60000},
		{"GATEWAY_ARCHIVE_AGE_MS", &c.archiveAge, 3600000},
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
