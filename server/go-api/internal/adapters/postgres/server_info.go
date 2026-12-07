package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// SaveAdminOnboarding 在 ctx 下替换引导状态，数据库更新失败不产生额外配置事件。
func (s *IdentityStore) SaveAdminOnboarding(ctx context.Context, value bool) error {
	return s.queries.SaveAdminOnboarding(ctx, value)
}

// ServerMetadata 读取 ctx 下指定 key 的原 JSON 值；缺失用 nil 表示，其他数据库错误保留。
func (s *IdentityStore) ServerMetadata(ctx context.Context, key string) (json.RawMessage, error) {
	value, e := s.queries.ServerMetadata(ctx, key)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	return value, e
}

// ServerVersions 在 ctx 下读取原历史；返回新切片，不改 worker 的版本记录。
func (s *IdentityStore) ServerVersions(ctx context.Context) ([]domain.VersionRecord, error) {
	rows, e := s.queries.ServerVersionHistory(ctx)
	if e != nil {
		return nil, e
	}
	result := make([]domain.VersionRecord, 0, len(rows))
	for _, r := range rows {
		result = append(result, domain.VersionRecord{ID: r.ID, CreatedAt: r.CreatedAt, Version: r.Version})
	}
	return result, nil
}

// ServerUsersUsage 在 ctx 下转换 sqlc 统计，保留原计数/用量及配额 null。
func (s *IdentityStore) ServerUsersUsage(ctx context.Context) ([]domain.ServerUserUsage, error) {
	rows, e := s.queries.ServerUserStatistics(ctx)
	if e != nil {
		return nil, e
	}
	result := make([]domain.ServerUserUsage, 0, len(rows))
	for _, r := range rows {
		result = append(result, domain.ServerUserUsage{UserID: r.UserId, UserName: r.UserName, QuotaSize: r.QuotaSizeInBytes, Photos: r.Photos, Videos: r.Videos, Usage: r.Usage, UsagePhotos: r.UsagePhotos, UsageVideos: r.UsageVideos})
	}
	return result, nil
}

// SaveServerConfig 在 ctx 下保存完整差异对象 value，不保存默认值或改写其他元数据键。
func (s *IdentityStore) SaveServerConfig(ctx context.Context, value json.RawMessage) error {
	return s.queries.SaveServerConfig(ctx, value)
}
