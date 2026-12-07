package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// backupExclusions 在 ctx 下按原集成 id 及配置选择实际外部库，返回非空路径的原 scopes，不改变库或原片。
func (s *FutoJobs) backupExclusions(ctx context.Context, id string, integration *domain.FutoImmichIntegration) ([]string, error) {
	if integration == nil || integration.ID != id || s.integrations.maintenance {
		return nil, nil
	}
	var config struct {
		Libraries []string `json:"libraries"`
	}
	if e := json.Unmarshal(integration.Configuration, &config); e != nil {
		return nil, e
	}
	if config.Libraries == nil {
		return nil, errors.New("Invalid selected backup libraries")
	}
	state, e := s.integrations.Get(ctx)
	if e != nil {
		return nil, e
	}
	type scope struct {
		Paths    []string `json:"paths"`
		Patterns []string `json:"patterns"`
	}
	scopes := []scope{}
	anyPatterns := false
	for _, library := range state.ImmichState.Libraries {
		selected := false
		for _, id := range config.Libraries {
			if id == "all" || id == library.ID {
				selected = true
			}
		}
		if !selected || len(library.ImportPaths) == 0 {
			continue
		}
		patterns := library.ExclusionPatterns
		if patterns == nil {
			patterns = []string{}
		}
		scopes = append(scopes, scope{library.ImportPaths, patterns})
		anyPatterns = anyPatterns || len(patterns) > 0
	}
	args := []string{}
	if anyPatterns {
		for _, scope := range scopes {
			raw, e := domain.FutoJSON(scope)
			if e != nil {
				return nil, e
			}
			args = append(args, "--iexclude-scoped-glob", string(raw))
		}
	}
	return args, nil
}

// cleanupDatabaseDumps 在 ctx 下读取原未缓存系统配置，并把真实 keepLastAmount 交给同一备份文件清理端口。
func (s *FutoJobs) cleanupDatabaseDumps(ctx context.Context) error {
	config, e := s.integrations.info.Configuration(ctx, "admin", false)
	if e != nil {
		return e
	}
	backup, ok := config["backup"].(map[string]any)
	if !ok {
		return errors.New("Invalid database backup configuration")
	}
	database, ok := backup["database"].(map[string]any)
	if !ok {
		return errors.New("Invalid database backup configuration")
	}
	keep, ok := database["keepLastAmount"].(float64)
	if !ok {
		return errors.New("Invalid database backup retention")
	}
	return s.databaseDumps.Cleanup(ctx, keep)
}
