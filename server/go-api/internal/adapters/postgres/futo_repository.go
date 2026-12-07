package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// FutoBackend 在 ctx 下按原 UUID 列查询配置，非法 UUID 错误不改成查无记录。
func (s *IdentityStore) FutoBackend(ctx context.Context, id string) (*domain.FutoBackendRecord, error) {
	r, e := s.queries.ReadFutoBackend(ctx, id)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	return &domain.FutoBackendRecord{ID: r.ID, Configuration: r.Configuration}, nil
}

// futoRepositoryRecord 将生成模型转换为内部索引，原 null/JSON 原样保留。
func futoRepositoryRecord(r sqlcgen.FutoBackupsRepository) domain.FutoRepositoryRecord {
	return domain.FutoRepositoryRecord{ID: r.ID, RemoteID: r.RemoteId, BackendID: r.BackendId, Name: r.Name, RetentionPolicy: r.RetentionPolicy, FutoPlacement: domain.FutoPlacement{SiteCode: r.SiteCode, StorageClusterCode: r.StorageClusterCode}}
}

// FutoRepositories 在 ctx 下返回原无排序行，读取失败传播。
func (s *IdentityStore) FutoRepositories(ctx context.Context) ([]domain.FutoRepositoryRecord, error) {
	rows, e := s.queries.ListFutoRepositories(ctx)
	out := make([]domain.FutoRepositoryRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, futoRepositoryRecord(r))
	}
	return out, e
}

// FutoRepository 在 ctx 下读取本地 ID，缺失返回 nil。
func (s *IdentityStore) FutoRepository(ctx context.Context, id string) (*domain.FutoRepositoryRecord, error) {
	r, e := s.queries.ReadFutoRepository(ctx, id)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	v := futoRepositoryRecord(r)
	return &v, nil
}

// CreateFutoRepository 在 ctx 下只插入原仓库行，不把后续路径插入并入不同于原版的事务。
func (s *IdentityStore) CreateFutoRepository(ctx context.Context, r domain.FutoRepositoryRecord) error {
	policy := []byte(r.RetentionPolicy)
	if string(policy) == "null" {
		policy = nil
	}
	return s.queries.CreateFutoRepository(ctx, sqlcgen.CreateFutoRepositoryParams{ID: r.ID, RemoteId: r.RemoteID, BackendId: r.BackendID, Name: r.Name, RetentionPolicy: policy, SiteCode: r.SiteCode, StorageClusterCode: r.StorageClusterCode})
}

// UpdateFutoRepositoryName 在 ctx 下同步原远端名称/放置，retention 缺失不写，null 写 SQL NULL。
func (s *IdentityStore) UpdateFutoRepositoryName(ctx context.Context, r domain.FutoRepositoryRecord, retention json.RawMessage) error {
	value := []byte(retention)
	if string(retention) == "null" {
		value = nil
	}
	return s.queries.UpdateFutoRepository(ctx, sqlcgen.UpdateFutoRepositoryParams{ID: r.ID, Name: r.Name, SiteCode: r.SiteCode, StorageClusterCode: r.StorageClusterCode, RetentionPresent: len(retention) > 0, Retention: value})
}

// FutoRepositoryPaths 在 ctx 下保留原无 ORDER BY 路径读取。
func (s *IdentityStore) FutoRepositoryPaths(ctx context.Context) ([]domain.FutoRepositoryPaths, error) {
	rows, e := s.queries.ListFutoRepositoryPaths(ctx)
	out := make([]domain.FutoRepositoryPaths, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.FutoRepositoryPaths{RepositoryID: r.RepositoryId, Path: r.Path})
	}
	return out, e
}

// AddFutoRepositoryPath 在 ctx 下原样写入，重复路径由原唯一约束拒绝。
func (s *IdentityStore) AddFutoRepositoryPath(ctx context.Context, id, path string) error {
	return s.queries.AddFutoRepositoryPath(ctx, sqlcgen.AddFutoRepositoryPathParams{RepositoryId: id, Path: path})
}

// DeleteFutoRepositoryPath 在 ctx 下精确删除本仓库的指定路径。
func (s *IdentityStore) DeleteFutoRepositoryPath(ctx context.Context, id, path string) error {
	return s.queries.DeleteFutoRepositoryPath(ctx, sqlcgen.DeleteFutoRepositoryPathParams{RepositoryId: id, Path: path})
}

// FutoRepositoryMetrics 在 ctx 下投影原统计；lastBackup 为 null 时原可选链产生 undefined，JSON 必须省略。
// 其余统计 null 保留，实际时间使用 JS 毫秒 UTC。
func (s *IdentityStore) FutoRepositoryMetrics(ctx context.Context) ([]domain.FutoRepositoryMetric, error) {
	rows, e := s.queries.ListFutoRepositoryMetrics(ctx)
	out := make([]domain.FutoRepositoryMetric, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.FutoRepositoryMetric{RepositoryID: r.RepositoryId, Value: futoMetricJSON(r)})
	}
	return out, e
}

// futoMetricJSON 使用原单仓库统计字段顺序与可选时间，不合成备份状态。
func futoMetricJSON(r sqlcgen.FutoBackupsLocalMetric) json.RawMessage {
	var at *string
	if r.LastBackup != nil {
		v := r.LastBackup.UTC().Format("2006-01-02T15:04:05.000Z")
		at = &v
	}
	value, _ := json.Marshal(struct {
		Size     int64                                    `json:"sizeBytes"`
		At       *string                                  `json:"lastBackup,omitempty"`
		Status   *sqlcgen.FutoBackupsLastBackupStatusEnum `json:"lastBackupStatus"`
		Duration *int32                                   `json:"lastBackupDuration"`
	}{r.SizeBytes, at, r.LastBackupStatus, r.LastBackupDuration})
	return value
}

// FutoLocalRepositoryMetric 在 ctx 下限定本地 ID 读取；空行使用原默认值，查询异常不得伪装默认统计。
func (s *IdentityStore) FutoLocalRepositoryMetric(ctx context.Context, id string) (json.RawMessage, error) {
	r, e := s.queries.ReadFutoLocalRepositoryMetric(ctx, id)
	if errors.Is(e, pgx.ErrNoRows) {
		return json.RawMessage(`{"sizeBytes":0}`), nil
	}
	if e != nil {
		return nil, e
	}
	return futoMetricJSON(r), nil
}

// FutoLocalRepositoryPaths 在 ctx 下只读取当前仓库路径，保留原行顺序。
func (s *IdentityStore) FutoLocalRepositoryPaths(ctx context.Context, id string) ([]string, error) {
	return s.queries.ReadFutoLocalRepositoryPaths(ctx, id)
}

// FutoMasterKey 在 ctx 下读取原密钥，不新建、重写或输出安装身份。
func (s *IdentityStore) FutoMasterKey(ctx context.Context) (string, error) {
	data, e := s.queries.ReadFutoMasterKey(ctx)
	if e != nil {
		return "", e
	}
	var value map[string]json.RawMessage
	if e = json.Unmarshal(data, &value); e != nil {
		return "", e
	}
	var key *string
	if e = json.Unmarshal(value["key"], &key); e != nil {
		return "", e
	}
	if key == nil {
		return "", errors.New("backup master key is missing")
	}
	return *key, nil
}

// ReconfigureFutoRepository 在 ctx 下更新已初始化的新远端索引，不重置原路径和保留策略。
func (s *IdentityStore) ReconfigureFutoRepository(ctx context.Context, r domain.FutoRepositoryRecord) error {
	return s.queries.ReconfigureFutoRepository(ctx, sqlcgen.ReconfigureFutoRepositoryParams{ID: r.ID, RemoteId: r.RemoteID, BackendId: r.BackendID, Name: r.Name, SiteCode: r.SiteCode, StorageClusterCode: r.StorageClusterCode})
}

// DeleteFutoRepository 在 ctx 下保持原任务删除与本地登记删除的单事务边界；远端不参与事务。
func (s *IdentityStore) DeleteFutoRepository(ctx context.Context, id string) error {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)
	if e = q.DeleteFutoRepositoryJobs(ctx, id); e != nil {
		return e
	}
	if e = q.DeleteFutoRepository(ctx, id); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
