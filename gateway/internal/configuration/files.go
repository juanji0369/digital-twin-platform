package configuration

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/diagnostics"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type diskDevice struct {
	ID            string                `json:"id"`
	Communication []model.Communication `json:"communication"`
}

type diskConfig struct {
	ReportInterval uint32       `json:"reportInterval"`
	Devices        []diskDevice `json:"devices"`
}

var ErrInvalid = errors.New("运行配置无效")
var errVersionInvalid = errors.New("版本号无效")
var errConfigMissing = errors.New("生效配置文件缺失")

func Empty(id string) model.Configuration {
	return model.Configuration{GatewayID: id, ReportInterval: 1000, Devices: []model.Device{}}
}

func Load(dir, id string) (model.Configuration, uint64, error) {
	initial := Empty(id)
	data, err := os.ReadFile(filepath.Join(dir, "version"))
	// 没有版本指针属于首次启动，按版本 0 的默认配置运行。
	if errors.Is(err, os.ErrNotExist) {
		return initial, 0, nil
	}
	if err != nil {
		return initial, 0, err
	}
	v, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return initial, 0, fmt.Errorf("%w: %v", errVersionInvalid, err)
	}
	// version 文件保存唯一的生效版本号。只按它定位 JSON，避免把残留文件读成当前配置。
	data, err = os.ReadFile(filepath.Join(dir, fmt.Sprintf("config.%d.json", v)))
	if errors.Is(err, os.ErrNotExist) {
		return initial, 0, fmt.Errorf("%w: %v", errConfigMissing, err)
	}
	if err != nil {
		return initial, 0, err
	}
	var disk diskConfig
	if err = json.Unmarshal(data, &disk); err != nil {
		return initial, 0, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	// 版本 0 只接受默认空配置，避免将实际设备配置当作初始基线。
	if disk.ReportInterval == 0 || disk.Devices == nil || v == 0 && (len(disk.Devices) != 0 || disk.ReportInterval != 1000) {
		return initial, 0, ErrInvalid
	}
	// 磁盘上省略网关归属，恢复设备时统一绑定本次启动的网关标识。
	cfg := Empty(id)
	cfg.ReportInterval = disk.ReportInterval
	for _, d := range disk.Devices {
		cfg.Devices = append(cfg.Devices, model.Device{ID: d.ID, GatewayID: id, Communication: d.Communication})
	}
	return cfg, v, nil
}

func ErrorCode(err error, fallback string) string {
	// errors.Is 能识别被包装过的错误，由故障类型决定对外状态码。
	switch {
	case errors.Is(err, errVersionInvalid):
		return "CONFIG_VERSION_INVALID"
	case errors.Is(err, ErrInvalid):
		return "CONFIG_INVALID"
	case errors.Is(err, errConfigMissing):
		return "CONFIG_FILE_MISSING"
	default:
		return diagnostics.FileErrorCode(err, fallback)
	}
}

func Save(dir string, c model.Configuration, v uint64) error {
	// 把运行配置转成磁盘格式，只保存上报间隔和设备通信定义。
	disk := diskConfig{ReportInterval: c.ReportInterval, Devices: make([]diskDevice, 0, len(c.Devices))}
	for _, d := range c.Devices {
		disk.Devices = append(disk.Devices, diskDevice{ID: d.ID, Communication: d.Communication})
	}
	raw, err := json.Marshal(disk)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer directory.Close()
	name := fmt.Sprintf("config.%d.json", v)
	// 版本指针只能引用已经同步到磁盘的完整文件。
	if err = replaceFile(directory, name, raw); err != nil {
		return err
	}
	if err = replaceFile(directory, "version", []byte(strconv.FormatUint(v, 10))); err != nil {
		return err
	}
	// 确认新版本指针已落盘后再清理旧版本，启动读取始终有完整文件可用。
	entries, err := directory.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		old := entry.Name()
		if old == name || entry.IsDir() || !strings.HasPrefix(old, "config.") || !strings.HasSuffix(old, ".json") {
			continue
		}
		if _, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(old, "config."), ".json"), 10, 64); err == nil {
			if err = os.Remove(filepath.Join(dir, old)); err != nil {
				return err
			}
		}
	}
	return nil
}

func replaceFile(dir *os.File, name string, data []byte) error {
	// 在相同目录写临时文件，保证最终重命名发生在同一文件系统。
	f, err := os.CreateTemp(dir.Name(), ".pending-*")
	if err != nil {
		return err
	}
	// 写入或重命名失败时清理临时文件，成功重命名后原临时路径已经不存在。
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	// 只有写入、同步和关闭均成功，才用原子重命名替换目标路径。
	if err = os.Rename(f.Name(), filepath.Join(dir.Name(), name)); err != nil {
		return err
	}
	// 同步目录项，让新的文件名也持久化。
	return dir.Sync()
}
