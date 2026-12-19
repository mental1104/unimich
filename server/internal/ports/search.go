package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// SearchStore 只读搜索协议，不允许搜索触发媒体重写或数据库迁移。
type SearchStore interface {
	SearchAlbumMedia(context.Context, string, bool, []domain.AlbumMediaFilter) ([]*domain.AlbumMedia, error)
	SearchAggregate(context.Context, string, domain.AggregateQuery) (domain.AggregateTable, error)
	SearchCollection(context.Context, string, domain.CollectionSearch) (domain.SearchPage, int64, error)
	// SearchLegacyRandom 按 userID/elevated 与旧条件执行数据库随机抽样，带原推荐评级门禁。
	SearchLegacyRandom(context.Context, string, bool, domain.MetadataSearch) ([]domain.AssetDetail, error)
	// SearchStructuredRandom 按 userID 和已授权筛选树随机取样，不加旧回收站默认值。
	SearchStructuredRandom(context.Context, string, domain.StructuredSearch) ([]domain.AssetDetail, error)
	// SearchLarge 按 userID/elevated、旧条件和 minFileSize 读取真实 EXIF 大小排序，强制返回 EXIF。
	SearchLarge(context.Context, string, bool, domain.MetadataSearch, int64) ([]domain.AssetDetail, error)
	// SearchLegacyCount 按 userID/elevated 和旧条件计数，不装配资产或套用分页。
	SearchLegacyCount(context.Context, string, bool, domain.MetadataSearch) (int64, error)
	// SearchStructuredCount 按 userID 和已授权筛选树计数，不引入默认回收站或目录文字分流。
	SearchStructuredCount(context.Context, string, domain.StructuredSearch) (int64, error)
	// SearchExplore 在 ctx 下按原全库城市门槛和本人最近创建图片读取探索分组。
	SearchExplore(context.Context, string) ([]domain.ExploreGroup, error)
	// SearchCityAssets 在 ctx 下按原递归城市分组查询真实代表图片，保留评级/时间线/伙伴范围以及空城市行为。
	SearchCityAssets(context.Context, string) ([]domain.AssetDetail, error)
	// SearchSuggestions 在 ctx 下读取本人及有效时间线伙伴的非空 timeline EXIF 字段，不包含锁定/归档/已删除资产。
	SearchSuggestions(context.Context, string, domain.SearchSuggestion) ([]*string, error)
	// SearchStructured 在 ctx 下执行已解析权限及分页的 query，userID 仍限制所有锁定资产。
	SearchStructured(ctx context.Context, userID string, query domain.StructuredSearch) (domain.SearchPage, error)
	// SearchMetadata 在 ctx 下按 userID/elevated 的实际权限搜索 query，返回分页真实资产。
	SearchMetadata(ctx context.Context, userID string, elevated bool, query domain.MetadataSearch) (domain.SearchPage, error)
	// CanDownloadAlbum 在 ctx 下判断 userID 是否拥有 albumID 的读取权限；不要求额外密钥 scope。
	CanDownloadAlbum(ctx context.Context, userID, albumID string) (bool, error)
	// SearchAlbumText 在 ctx 下返回 userID 可读且与 text 匹配的目录，不跨用户读取个人大组映射。
	SearchAlbumText(ctx context.Context, userID, text string) ([]string, error)
}

// AlbumCountCache 仅缓存授权后的计数和匿名成员摘要，不存储查询条件或原始资产 ID。
type AlbumCountCache interface {
	AlbumCacheAvailable(context.Context) bool
	ReadAlbumSnapshot(context.Context, string) string
	CompareAlbumSnapshot(context.Context, string, string, string)
	ReadAlbumCount(context.Context, string) (int64, bool)
	WriteAlbumCount(context.Context, string, int64)
}
