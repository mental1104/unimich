package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// SetConfigurationDependencies 在受理 HTTP 前绑定同一代计划和事件；运行中不得替换依赖。
func (s *FutoIntegrations) SetConfigurationDependencies(schedules *FutoSchedules, events ports.FutoIntegrationEvents) {
	s.schedules = schedules
	s.events = events
}

// Configure 在 ctx 下按原顺序更新/创建仓库、计划、配置和路径，最后发布公开集成；不做跨工具事务回滚。
// 原 LockRepository 的 try/finally 返回 Promise 前已释放 Symbol 锁，因此不能在 Go 中额外串行化整个异步操作。
// 已受理写入沿用原仓库进程生命周期，不因 HTTP 断连取消；parent 关闭仍会终止后续依赖操作。
func (s *FutoIntegrations) Configure(ctx context.Context, dto domain.FutoIntegrationUpdate) (string, error) {
	if s.maintenance {
		return "", fault(domain.Invalid, "Immich integration is not enabled.")
	}
	ctx, release := s.repositories.operationContext(ctx)
	defer release()
	if s.schedules == nil || s.events == nil {
		return "", errors.New("backup integration configuration dependencies unavailable")
	}
	// 显式非空绑定在读取旧集成前检查；空字符串绕过预检，但在后续创建路径保持原 nullish 语义。
	if dto.RepositoryID != nil && *dto.RepositoryID != "" {
		row, e := s.repositories.store.FutoRepository(ctx, *dto.RepositoryID)
		if e != nil {
			return "", e
		}
		if row == nil {
			return "", fault(domain.Missing, "Specified repository does not exist")
		}
	}
	previous, e := s.store.FutoImmichIntegration(ctx)
	if e != nil {
		return "", e
	}
	repositoryID := ""
	if previous != nil {
		repositoryID = previous.ID
	}
	if dto.RepositoryID != nil {
		repositoryID = *dto.RepositoryID
	}
	patch := domain.FutoRepositoryUpdate{Name: &dto.Name, Worm: &dto.Worm, RetentionPolicy: dto.RetentionPolicy}
	if repositoryID != "" {
		_, e = s.repositories.Update(ctx, repositoryID, "", patch)
	} else {
		var value json.RawMessage
		value, e = s.repositories.Create(ctx, "", patch)
		if e == nil {
			var id struct {
				ID string `json:"id"`
			}
			e = json.Unmarshal(value, &id)
			repositoryID = id.ID
		}
	}
	if e != nil {
		return "", e
	}
	repositories := []string{repositoryID}
	p := domain.FutoSchedulePatch{Cron: &dto.Cron, Paused: dto.Paused, Repositories: &repositories}
	scheduleID := ""
	if previous != nil {
		scheduleID = previous.ScheduleID
	}
	if scheduleID != "" {
		_, e = s.schedules.Apply(ctx, scheduleID, p)
	} else {
		name := "Immich Backup"
		p.Name = &name
		if p.Paused == nil {
			paused := false
			p.Paused = &paused
		}
		var row *domain.FutoScheduleStatus
		row, e = s.schedules.Create(ctx, p)
		if e == nil {
			scheduleID = row.ID
		}
	}
	if e != nil {
		return "", e
	}
	configuration, e := domain.FutoJSON(struct {
		DataFolders         []string `json:"dataFolders"`
		BackupConfiguration bool     `json:"backupConfiguration"`
		Libraries           []string `json:"libraries"`
	}{dto.DataFolders, dto.BackupConfiguration, dto.Libraries})
	if e != nil {
		return "", e
	}
	if e = s.store.SaveFutoImmichIntegration(ctx, domain.FutoImmichIntegration{ID: repositoryID, ScheduleID: scheduleID, Configuration: configuration}); e != nil {
		return "", e
	}
	if e = s.syncPaths(ctx, repositoryID, configuration); e != nil {
		return "", e
	}
	s.repositories.backend.RepositoryTelemetry("Configured Immich integration", map[string]any{"repositoryId": repositoryID, "scheduleId": scheduleID})
	value, e := s.Get(ctx)
	if e != nil {
		return "", e
	}
	_ = s.events.IntegrationUpdated(ctx, value)
	return repositoryID, nil
}
