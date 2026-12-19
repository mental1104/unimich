package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// TagStore 提供原标签树、闭包和媒体关联，不执行文件写入；ctx 取消须停止数据库操作。
type TagStore interface {
	DiscoverTags(context.Context, string) (domain.TagDiscovery, error)
	TagRules
	TagUsage(ctx context.Context, owner string) ([]domain.TagUsage, error)
	// OwnedTagIDs 返回 userID 拥有的 ids 子集，空列表不查询。
	OwnedTagIDs(ctx context.Context, userID string, ids []string) ([]string, error)
	// Tag 读取 id，缺失返回 ErrNotFound。
	Tag(ctx context.Context, id string) (domain.Tag, error)
	// TagValue 查 userID/value，缺失返回 ErrNotFound。
	TagValue(ctx context.Context, userID, value string) (domain.Tag, error)
	// Tags 按原数据库 value 顺序返回 userID 的全部标签。
	Tags(ctx context.Context, userID string) ([]domain.Tag, error)
	// CreateTag 为 userID 创建完整 value、可空 parent/color，单语句补齐祖先闭包。
	CreateTag(ctx context.Context, userID, value string, parent, color *string) (domain.Tag, error)
	// UpsertTag 为 userID/value 复用或创建记录，parent 可空，保留原冲突更新和闭包行为。
	UpsertTag(ctx context.Context, userID, value string, parent *string) (domain.Tag, error)
	// UpdateTag 在事务中更改 id 的 value 和可选颜色，递归改写后代完整路径；冲突整体回滚。
	UpdateTag(ctx context.Context, id, value string, color *string, setColor bool) (domain.Tag, error)
	// DeleteTag 删除 id，并由原 FK 级联删除后代与关联。
	DeleteTag(ctx context.Context, id string) error
	// DescendantTagAssets 返回 id 及闭包后代直接关联的去重资产。
	DescendantTagAssets(ctx context.Context, id string) ([]string, error)
	// AttachedTagAssets 查 id 已直接关联的 ids 子集，不展开后代。
	AttachedTagAssets(ctx context.Context, id string, ids []string) ([]string, error)
	// AddTagAssets 为 id 插入 ids，使用原普通插入的冲突失败语义。
	AddTagAssets(ctx context.Context, id string, ids []string, source string) error
	// BulkTagAssets 插入 tags/assets 笛卡尔积，忽略已有关系，返回本次新增的资产 ID（每关系一项）。
	BulkTagAssets(ctx context.Context, tags, assets []string, source string) ([]string, error)
	// RemoveTagAssets 删除 id 与 ids 的直接关联，不删除资产或后代。
	RemoveTagAssets(ctx context.Context, id string, ids []string) error
	// RefreshAssetTags 用 id 的实际全部标签更新 EXIF 和 tags 编辑锁，缺失资产返回错误。
	RefreshAssetTags(ctx context.Context, id string) error
}

type TagRules interface {
	ListTagRules(context.Context, string) ([]domain.TagRule, error)
	PreviewTagRule(context.Context, string, domain.TagRuleDraft, bool) (domain.TagRulePreview, error)
	ChangeTagRule(context.Context, string, string, string) error
	TagRuleResults(context.Context, string, string, string, bool) ([]string, error)
	TagRuleProgress(context.Context) (domain.TagRuleProgress, error)
}
