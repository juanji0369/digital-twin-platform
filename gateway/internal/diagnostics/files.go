package diagnostics

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

var logName = regexp.MustCompile(`^gateway(?:-[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}-[0-9]{2}-[0-9]{2}\.[0-9]{3}-(?:size|time)(?:-[0-9]+)?)?\.jsonl$`)

type FileInfo struct {
	Name string
	Size int64
}

func List(dir string) ([]FileInfo, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []FileInfo
	// 远程列表只展示符合网关命名规则的普通日志文件。
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !logName.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		// 日志轮转期间文件可能在枚举后消失，此时继续列出其余文件。
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files = append(files, FileInfo{Name: entry.Name(), Size: info.Size()})
	}
	// 按文件名倒序，带同一时间格式的归档文件会按较新的时间排在前面。
	sort.Slice(files, func(i, j int) bool { return files[i].Name > files[j].Name })
	return files, nil
}

func Open(dir, name string) (*os.File, int64, error) {
	if name == "" {
		name = "gateway.jsonl"
	}
	// 先校验文件名，再拼接本地路径，限制请求可访问的范围。
	if !logName.MatchString(name) {
		return nil, 0, os.ErrInvalid
	}
	path := filepath.Join(dir, name)
	// 检查路径本身的类型，只允许普通文件。
	info, err := os.Lstat(path)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, os.ErrInvalid
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	// 从已打开的文件句柄取得大小，后续分块传输按这个大小读取。
	info, err = file.Stat()
	if err != nil {
		file.Close()
		return nil, 0, err
	}
	return file, info.Size(), nil
}
