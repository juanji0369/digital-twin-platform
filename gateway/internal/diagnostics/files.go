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
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !logName.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files = append(files, FileInfo{Name: entry.Name(), Size: info.Size()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name > files[j].Name })
	return files, nil
}

func Open(dir, name string) (*os.File, int64, error) {
	if name == "" {
		name = "gateway.jsonl"
	}
	if !logName.MatchString(name) {
		return nil, 0, os.ErrInvalid
	}
	path := filepath.Join(dir, name)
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
	info, err = file.Stat()
	if err != nil {
		file.Close()
		return nil, 0, err
	}
	return file, info.Size(), nil
}
