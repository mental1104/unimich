package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// Delete 在 ctx 下先取消并等待本代仓库任务，再删除原本地索引和账本；远端文件、快照和日志不删除。
// cancelAll 在 HTTP 装配前绑定，避免仓库与任务构造依赖成环；缺失依赖必须失败而非跳过取消。
func (s *FutoRepositories) Delete(ctx context.Context, id string) error {
	ctx, release := s.operationContext(ctx)
	defer release()
	if s.cancelAll == nil {
		return errors.New("backup job cancellation unavailable")
	}
	if e := s.cancelAll(ctx, id); e != nil {
		return e
	}
	if e := s.store.DeleteFutoRepository(ctx, id); e != nil {
		return e
	}
	s.backend.RepositoryTelemetry("Deleted repository", map[string]any{"repositoryId": id})
	_ = s.events.RepositoryEvent(ctx, "RepositoryDelete", id, nil)
	return nil
}

// SetJobCancellation 只在 HTTP 受理前绑定真实取消流程，运行期间不得替换。
func (s *FutoRepositories) SetJobCancellation(cancel func(context.Context, string) error) {
	s.cancelAll = cancel
}

// SyncDeletion 在 ctx 下只把提供方的明确 HTTP 404 当作已删除；本地 ENOENT、权限和网络错误保留失败。
// 本地登记已经缺失时幂等成功，不访问远端，也不发送重复删除事件。
func (s *FutoRepositories) SyncDeletion(ctx context.Context, id string) (bool, error) {
	ctx, release := s.operationContext(ctx)
	defer release()
	row, e := s.store.FutoRepository(ctx, id)
	if e != nil {
		return false, e
	}
	if row == nil {
		return true, nil
	}
	config, e := s.backendByID(ctx, row.BackendID)
	if e != nil {
		return false, e
	}
	_, e = s.backend.ReadRepository(ctx, config, row.RemoteID)
	if e == nil {
		return false, nil
	}
	var provider *domain.FutoProviderFailure
	if !errors.As(e, &provider) || provider.Status != 404 {
		return false, e
	}
	if e = s.Delete(ctx, id); e != nil {
		return false, e
	}
	return true, nil
}

// Reconfigure 在 ctx 下创建并真实初始化新远端后再切换索引，旧快照保留在旧后端，不迁移或删除。
// 保留原非事务边界：初始化失败可能留下新空目录，索引写入失败不能宣称远端已回滚。
func (s *FutoRepositories) Reconfigure(ctx context.Context, id, backendID string) (json.RawMessage, error) {
	ctx, release := s.operationContext(ctx)
	defer release()
	row, e := s.store.FutoRepository(ctx, id)
	if e != nil {
		return nil, e
	}
	if row == nil {
		return nil, fault(domain.Missing, "Repository not found locally")
	}
	config, e := s.backendByID(ctx, backendID)
	if e != nil {
		return nil, e
	}
	name := "Immich"
	if s.fallbackName != "" {
		name = s.fallbackName
	}
	if row.Name != nil {
		name = *row.Name
	}
	// 读取旧远端名称是 best effort，旧后端故障不能阻止切换。
	if previous, err := s.backendByID(ctx, row.BackendID); err == nil {
		if remote, err := s.backend.ReadRepository(ctx, previous, row.RemoteID); err == nil {
			name = ""
			if remote.Name != nil {
				name = *remote.Name
			}
		}
	}
	worm := false
	remote, e := s.backend.CreateRepository(ctx, config, domain.FutoRepositoryUpdate{Name: &name, Worm: &worm})
	if e != nil {
		return nil, e
	}
	endpoint, e := s.backend.RepositoryEndpoint(ctx, config, remote.ID)
	if e != nil {
		return nil, e
	}
	password, e := s.derivedPassword(ctx, remote.ID)
	if e != nil {
		return nil, e
	}
	if e = s.restic.Init(ctx, endpoint, password, remote.FutoPlacement); e != nil {
		return nil, e
	}
	row.RemoteID, row.BackendID, row.Name, row.FutoPlacement = remote.ID, backendID, remote.Name, remote.FutoPlacement
	if e = s.store.ReconfigureFutoRepository(ctx, *row); e != nil {
		return nil, e
	}
	record, paths, metric, e := s.localProjection(ctx, id)
	if e != nil {
		return nil, e
	}
	// 原顺序为 local -> remote -> backends，删除 id 后广播；HTTP 单独把本地 id 放在首位。
	local, _ := domain.FutoJSON(struct {
		Metrics       json.RawMessage `json:"metrics"`
		Configuration json.RawMessage `json:"configuration"`
	}{metric, repositoryConfiguration(paths, record.RetentionPolicy)})
	value, e := domain.MergeFutoJSON(local, remote.Wire, repositoryBackends(backendID, config.Type, true, true))
	if e != nil {
		return nil, e
	}
	value, e = domain.DeleteFutoJSON(value, "id")
	if e != nil {
		return nil, e
	}
	_ = s.events.RepositoryEvent(ctx, "RepositoryUpdate", id, value)
	prefix, _ := domain.FutoJSON(struct {
		ID string `json:"id"`
	}{id})
	return domain.MergeFutoJSON(prefix, value)
}

// UseMaintenanceProfile 在受理前选择原独立模块的名称回退，不更改已有仓库名称。
func (s *FutoRepositories) UseMaintenanceProfile() { s.fallbackName = "Restored Repository" }
