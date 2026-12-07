package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// AssetMetadataStore 只处理原 asset_metadata 表；访问检查属于应用层，不写原片或 EXIF。
type AssetMetadataStore interface {
	// Metadata 在 ctx 下读取 id 的全部键，key 非 nil 时只查指定键；缺失返回空数组。
	Metadata(ctx context.Context, id string, key *string) ([]domain.AssetMetadata, error)
	// UpsertMetadata 在 ctx 下以单条语句写 items，冲突替换完整 JSON 对象，保留数据库时间触发器。
	UpsertMetadata(ctx context.Context, items []domain.AssetMetadata) ([]domain.AssetMetadata, error)
	// DeleteMetadata 在 ctx 下按 items 的资产/键事务删除，缺失键不报错；失败整体回滚。
	DeleteMetadata(ctx context.Context, items []domain.AssetMetadata) error
}
