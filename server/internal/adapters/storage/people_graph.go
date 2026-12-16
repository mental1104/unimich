package storage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// 账号 ID 来自数据库。索引和游标必须同时替换，不能先推进游标。
func (s *FramingIndex) graphPath(owner string) (string, error) {
	if !filepath.IsAbs(s.root) || len(owner) != 36 || filepath.Base(owner) != owner {
		return "", errors.New("invalid graph path")
	}
	return filepath.Join(s.root, "people-graph-v1-"+owner+".json"), nil
}
func (s *FramingIndex) LoadGraph(owner string, dst any) error {
	path, err := s.graphPath(owner)
	if err != nil {
		return err
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	return json.NewDecoder(file).Decode(dst)
}
func (s *FramingIndex) SaveGraph(owner string, src any) error {
	path, err := s.graphPath(owner)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(s.root, ".people-graph-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(src)
	if err == nil {
		err = file.Sync()
	}
	if e := file.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
