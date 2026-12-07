package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"sort"
	"time"
)

// remoteParameters 在 ctx 下按 backendID/remoteID 解析原远端仓库，尚无本地登记也能使用原安装密钥。
// 当前实际工具传输仅迁移 local；云代理和放置更新仍须单独迁移，不绕过代理伪称兼容。
func (s *FutoJobs) remoteParameters(ctx context.Context, backendID, remoteID string) (domain.FutoResticParameters, error) {
	config, e := s.repositories.backendByID(ctx, backendID)
	if e != nil {
		return domain.FutoResticParameters{}, e
	}
	if config.Type != "local" {
		return domain.FutoResticParameters{}, errors.New("Backup cloud execution transport is not migrated")
	}
	endpoint, e := s.repositories.backend.RepositoryEndpoint(ctx, config, remoteID)
	if e != nil {
		return domain.FutoResticParameters{}, e
	}
	password, e := s.repositories.derivedPassword(ctx, remoteID)
	return domain.FutoResticParameters{Endpoint: endpoint, Password: password}, e
}

// CheckImport 在 ctx 下校验远端 id 是否可用原密钥读取；backendID 解析错误仍传播，工具失败才返回 false。
// 不初始化、修改仓库或生成新密钥；读取任务沿用原受理后脱离 HTTP 取消的生命周期。
func (s *FutoJobs) CheckImport(ctx context.Context, id, backendID string) (bool, error) {
	ctx, release := s.repositories.operationContext(ctx)
	defer release()
	p, e := s.remoteParameters(ctx, backendID, id)
	if e != nil {
		return false, e
	}
	_, e = s.snapshotsForParameters(ctx, p)
	return e == nil, nil
}

// Import 在 ctx 下读取 id 的实际远端元信息并用 key list 验证密钥，再生成新的本地 ID 登记。
// backendID 必须实际存在；推断路径只用于原创建响应，不额外补写原实现未保存的路径行。
func (s *FutoJobs) Import(ctx context.Context, id, backendID string) (json.RawMessage, error) {
	ctx, release := s.repositories.operationContext(ctx)
	defer release()
	s.repositories.backend.RepositoryTelemetry("Running repository import", map[string]any{"repositoryId": id, "backendId": backendID})
	public, e := s.importRepository(ctx, id, backendID)
	if e != nil {
		s.repositories.backend.RepositoryTelemetry("Finished repository import", map[string]any{"repositoryId": id, "backendId": backendID})
	}
	return public, e
}

// importRepository 在 ctx 下按原非原子顺序执行 id/后台 backendID 的实际导入，返回已广播的公开仓库。
// 工具校验失败不写本地行，写行后的统计/事件失败不伪称跨工具和数据库事务回滚。
func (s *FutoJobs) importRepository(ctx context.Context, id, backendID string) (json.RawMessage, error) {
	config, e := s.repositories.backendByID(ctx, backendID)
	if e != nil {
		return nil, e
	}
	remote, e := s.repositories.backend.ReadRepository(ctx, config, id)
	if e != nil {
		return nil, e
	}
	localID := domain.NewFutoUUID()
	p, e := s.remoteParameters(ctx, backendID, remote.ID)
	if e != nil {
		return nil, e
	}
	p.Placement = remote.FutoPlacement
	if _, e = s.tool.RunFutoRestic(ctx, p, []string{"key", "list"}, nil); e != nil {
		return nil, e
	}
	paths := []string{}
	if snapshots, e := s.snapshotsForParameters(ctx, p); e == nil && len(snapshots) > 0 {
		// 原 Date 比较只到毫秒；相同时间维持工具原顺序，不另加 ID 排序。
		type entry struct {
			Time  time.Time
			Paths []string
		}
		values := []entry{}
		for _, raw := range snapshots {
			var item struct {
				Time  time.Time `json:"time"`
				Paths []string  `json:"paths"`
			}
			if json.Unmarshal(raw, &item) == nil {
				values = append(values, entry{item.Time, item.Paths})
			}
		}
		sort.SliceStable(values, func(i, j int) bool { return values[i].Time.After(values[j].Time) })
		if len(values) > 0 {
			paths = values[0].Paths
		}
	}
	row := domain.FutoRepositoryRecord{ID: localID, RemoteID: remote.ID, BackendID: backendID, Name: remote.Name, RetentionPolicy: json.RawMessage(`{"keepWithin":"60d"}`), FutoPlacement: remote.FutoPlacement}
	if e = s.repositories.store.CreateFutoRepository(ctx, row); e != nil {
		return nil, e
	}
	metric, e := s.repositories.store.FutoLocalRepositoryMetric(ctx, localID)
	if e != nil {
		return nil, e
	}
	public, e := repositoryPublic(remote, row, paths, metric, config.Type, true, true)
	if e != nil {
		return nil, e
	}
	s.repositories.backend.RepositoryTelemetry("Finished repository import", map[string]any{"repositoryId": id, "backendId": backendID})
	_ = s.events.RepositoryEvent(ctx, "RepositoryCreate", localID, public)
	return public, nil
}

// Inspect 在 ctx 下读取原真实仓库列表并筛选未登记项；backendID 空值表示所有后端。
// 每个真实快照读取独立失败时只省略该项 snapshots 字段，不把整个后端或已登记仓库误报为空。
func (s *FutoJobs) Inspect(ctx context.Context, backendID string) ([]json.RawMessage, error) {
	ctx, release := s.repositories.operationContext(ctx)
	defer release()
	list, e := s.repositories.List(ctx)
	if e != nil {
		return nil, e
	}
	out := []json.RawMessage{}
	for _, raw := range list {
		var value struct {
			ID            string          `json:"id"`
			Configuration json.RawMessage `json:"configuration"`
			Backends      *struct {
				Primary struct {
					ID string `json:"id"`
				} `json:"primary"`
			} `json:"backends"`
		}
		if e = json.Unmarshal(raw, &value); e != nil {
			return nil, e
		}
		if len(value.Configuration) > 0 && !bytes.Equal(bytes.TrimSpace(value.Configuration), []byte("null")) {
			continue
		}
		if value.Backends == nil || backendID != "" && value.Backends.Primary.ID != backendID {
			continue
		}
		public := raw
		if p, e := s.remoteParameters(ctx, value.Backends.Primary.ID, value.ID); e == nil {
			if snapshots, e := s.snapshotsForParameters(ctx, p); e == nil {
				extra, _ := domain.FutoJSON(struct {
					Snapshots []json.RawMessage `json:"snapshots"`
				}{snapshots})
				public, e = domain.MergeFutoJSON(raw, extra)
				if e != nil {
					return nil, e
				}
			}
		}
		out = append(out, public)
	}
	return out, nil
}
