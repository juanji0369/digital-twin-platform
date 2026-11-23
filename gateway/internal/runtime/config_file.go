package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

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

var errConfigInvalid = errors.New("运行配置无效")
var errVersionInvalid = errors.New("版本号无效")
var errConfigMissing = errors.New("生效配置文件缺失")

func emptyConfig(id string) model.Configuration {
	return model.Configuration{GatewayID: id, ReportInterval: 1000, Devices: []model.Device{}}
}

func loadConfig(dir, id string) (model.Configuration, uint64, error) {
	initial := emptyConfig(id)
	data, err := os.ReadFile(filepath.Join(dir, "version"))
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
	data, err = os.ReadFile(filepath.Join(dir, fmt.Sprintf("config.%d.json", v)))
	if errors.Is(err, os.ErrNotExist) {
		return initial, 0, fmt.Errorf("%w: %v", errConfigMissing, err)
	}
	if err != nil {
		return initial, 0, err
	}
	var disk diskConfig
	if err = json.Unmarshal(data, &disk); err != nil {
		return initial, 0, fmt.Errorf("%w: %v", errConfigInvalid, err)
	}
	if disk.ReportInterval == 0 || disk.Devices == nil || v == 0 && (len(disk.Devices) != 0 || disk.ReportInterval != 1000) {
		return initial, 0, errConfigInvalid
	}
	cfg := emptyConfig(id)
	cfg.ReportInterval = disk.ReportInterval
	for _, d := range disk.Devices {
		cfg.Devices = append(cfg.Devices, model.Device{ID: d.ID, GatewayID: id, Communication: d.Communication})
	}
	return cfg, v, nil
}

func fileErrorCode(err error, fallback string) string {
	switch {
	case errors.Is(err, errVersionInvalid):
		return "CONFIG_VERSION_INVALID"
	case errors.Is(err, errConfigInvalid):
		return "CONFIG_INVALID"
	case errors.Is(err, errConfigMissing):
		return "CONFIG_FILE_MISSING"
	case errors.Is(err, os.ErrPermission):
		return "FILE_PERMISSION_DENIED"
	case errors.Is(err, syscall.EROFS):
		return "FILE_READ_ONLY"
	case errors.Is(err, syscall.ENOSPC):
		return "FILE_DISK_FULL"
	default:
		return fallback
	}
}

func saveConfig(dir string, c model.Configuration, v uint64) error {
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
	f, err := os.CreateTemp(dir.Name(), ".pending-*")
	if err != nil {
		return err
	}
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
	if err = os.Rename(f.Name(), filepath.Join(dir.Name(), name)); err != nil {
		return err
	}
	return dir.Sync()
}
