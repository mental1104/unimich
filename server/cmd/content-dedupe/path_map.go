package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// pathMapping 仅由运维私有文件提供已核验的容器挂载到宿主机映射，不从 HTTP 或资产元数据接收。
type pathMapping struct{ Logical, Physical string }

func loadMappings(file string) ([]pathMapping, error) {
	if file == "" {
		return nil, nil
	}
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return nil, errors.New("Private regular mapping file required")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var maps []pathMapping
	if err = json.Unmarshal(raw, &maps); err != nil {
		return nil, err
	}
	for _, m := range maps {
		if !filepath.IsAbs(m.Logical) || !filepath.IsAbs(m.Physical) || m.Logical == "/" || m.Physical == "/" || filepath.Clean(m.Logical) != m.Logical || filepath.Clean(m.Physical) != m.Physical {
			return nil, errors.New("Invalid media mount mapping")
		}
	}
	sort.Slice(maps, func(i, j int) bool { return len(maps[i].Logical) > len(maps[j].Logical) })
	return maps, nil
}
func mappedPath(path string, maps []pathMapping) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", errors.New("Invalid indexed media path")
	}
	if len(maps) == 0 {
		return path, nil
	}
	for _, m := range maps {
		if path == m.Logical || strings.HasPrefix(path, m.Logical+string(filepath.Separator)) {
			rel, err := filepath.Rel(m.Logical, path)
			if err != nil || !filepath.IsLocal(rel) {
				return "", errors.New("Media path escaped its registered mount")
			}
			return filepath.Join(m.Physical, rel), nil
		}
	}
	return "", errors.New("Indexed path has no registered media mount")
}
