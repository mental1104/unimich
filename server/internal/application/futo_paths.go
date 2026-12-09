package application

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
)

// RefreshPaths 在进程 ctx 下按原集成选择同步登记路径；只改备份配置行，不扫描、创建或删除媒体。
// 所有选择先解析完成再写差分，坏配置不能悄悄解释为空集合并删除已有路径。
func (s *FutoIntegrations) RefreshPaths(ctx context.Context) error {
	if s.maintenance {
		return nil
	}
	integration, e := s.store.FutoImmichIntegration(ctx)
	if e != nil {
		return e
	}
	if integration == nil {
		return nil
	}
	return s.syncPaths(ctx, integration.ID, integration.Configuration)
}

// syncPaths 在 ctx 下使用本次调用的 repositoryID/configuration 同步路径；并发保存另一集成不能改写本请求的目标。
// RefreshPaths 使用当前持久化配置，Configure 则使用本次已保存的 DTO，保持原两个调用入口的取值边界。
func (s *FutoIntegrations) syncPaths(ctx context.Context, repositoryID string, configuration json.RawMessage) error {
	var config struct {
		Folders   *[]string `json:"dataFolders"`
		Backup    *bool     `json:"backupConfiguration"`
		Libraries *[]string `json:"libraries"`
	}
	if e := json.Unmarshal(configuration, &config); e != nil {
		return e
	}
	if config.Folders == nil || config.Backup == nil || config.Libraries == nil {
		return errors.New("backup integration configuration invalid")
	}
	state, e := s.Get(ctx)
	if e != nil {
		return e
	}
	allowed := map[string]bool{}
	for _, folder := range state.ImmichState.DataFolders {
		allowed[folder] = true
	}
	paths := []string{}
	seen := map[string]bool{}
	add := func(path string) {
		if !seen[path] {
			seen[path] = true
			paths = append(paths, path)
		}
	}
	for _, folder := range *config.Folders {
		if allowed[folder] {
			add(filepath.Join(s.mediaPath, folder))
		}
	}
	if *config.Backup {
		add(filepath.Join(s.mediaPath, "backups", "yucca"))
	}
	selected := map[string]bool{}
	for _, id := range *config.Libraries {
		selected[id] = true
	}
	for _, library := range state.ImmichState.Libraries {
		if selected["all"] || selected[library.ID] {
			for _, path := range library.ImportPaths {
				add(path)
			}
		}
	}
	current, e := s.repositories.store.FutoLocalRepositoryPaths(ctx, repositoryID)
	if e != nil {
		return e
	}
	existing := map[string]bool{}
	for _, path := range current {
		existing[path] = true
		if !seen[path] {
			if e = s.repositories.store.DeleteFutoRepositoryPath(ctx, repositoryID, path); e != nil {
				return e
			}
		}
	}
	for _, path := range paths {
		if !existing[path] {
			if e = s.repositories.store.AddFutoRepositoryPath(ctx, repositoryID, path); e != nil {
				return e
			}
		}
	}
	return nil
}
