package postgres

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// tagDomain 从 row 映射公开标签模型，不携带所属用户及内部更新游标。
func tagDomain(row sqlcgen.Tag) domain.Tag {
	return domain.Tag{ID: row.ID, Value: row.Value, ParentID: row.ParentId, Color: row.Color, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}
}

// OwnedTagIDs 在 ctx 下读取 userID 的 ids，保留原仅所有者可管理标签的规则。
func (s *MediaStore) OwnedTagIDs(ctx context.Context, userID string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	return s.q.OwnedTagIDs(ctx, sqlcgen.OwnedTagIDsParams{UserID: userID, Ids: ids})
}

// Tag 在 ctx 下读取 id；不存在时转换为端口 ErrNotFound。
func (s *MediaStore) Tag(ctx context.Context, id string) (domain.Tag, error) {
	row, e := s.q.TagByID(ctx, id)
	return tagDomain(row), databaseError(e)
}

// TagValue 在 ctx 下按 userID/value 精确查找，不进行大小写折叠或修剪。
func (s *MediaStore) TagValue(ctx context.Context, userID, value string) (domain.Tag, error) {
	row, e := s.q.TagByValue(ctx, sqlcgen.TagByValueParams{UserId: userID, Value: value})
	return tagDomain(row), databaseError(e)
}

// Tags 在 ctx 下按原 value 数据库排序读取 userID 的标签。
func (s *MediaStore) Tags(ctx context.Context, userID string) ([]domain.Tag, error) {
	rows, e := s.q.AllUserTags(ctx, userID)
	if e != nil {
		return nil, e
	}
	result := make([]domain.Tag, 0, len(rows))
	for _, row := range rows {
		result = append(result, tagDomain(row))
	}
	return result, nil
}

// CreateTag 在 ctx 下为 userID 的 value 创建含 parent/color 的标签与闭包，失败不留下半条树关系。
func (s *MediaStore) CreateTag(ctx context.Context, userID, value string, parent, color *string) (domain.Tag, error) {
	row, e := s.q.CreateTag(ctx, sqlcgen.CreateTagParams{UserID: userID, Value: value, ParentID: parent, Color: color})
	return tagDomain(sqlcgen.Tag(row)), e
}

// UpsertTag 在 ctx 下复用 userID/value 并按 parent 写回父关系与原闭包，不更新颜色。
func (s *MediaStore) UpsertTag(ctx context.Context, userID, value string, parent *string) (domain.Tag, error) {
	row, e := s.q.UpsertTagValue(ctx, sqlcgen.UpsertTagValueParams{UserID: userID, Value: value, ParentID: parent})
	return tagDomain(sqlcgen.Tag(row)), e
}

// UpdateTag 在 ctx 下事务更新 id 的 value 与可选 color；setColor 区分省略与显式 null，后代冲突整体回滚。
func (s *MediaStore) UpdateTag(ctx context.Context, id, value string, color *string, setColor bool) (domain.Tag, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return domain.Tag{}, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	previous, e := q.TagByID(ctx, id)
	if e != nil {
		return domain.Tag{}, e
	}
	row, e := q.UpdateTag(ctx, sqlcgen.UpdateTagParams{ID: id, Value: value, SetColor: setColor, Color: color})
	if e != nil {
		return domain.Tag{}, e
	}
	if previous.Value != value {
		if e = q.RenameTagDescendants(ctx, sqlcgen.RenameTagDescendantsParams{ID: id, Value: value}); e != nil {
			return domain.Tag{}, e
		}
	}
	if e = tx.Commit(ctx); e != nil {
		return domain.Tag{}, e
	}
	return tagDomain(row), nil
}

// DeleteTag 在 ctx 下删除 id，后代和闭包由原级联外键处理。
func (s *MediaStore) DeleteTag(ctx context.Context, id string) error { return s.q.DeleteTag(ctx, id) }

// DescendantTagAssets 在 ctx 下返回 id 的闭包子树关联资产去重列表。
func (s *MediaStore) DescendantTagAssets(ctx context.Context, id string) ([]string, error) {
	return s.q.DescendantTagAssets(ctx, id)
}

// AttachedTagAssets 在 ctx 下返回 id 直接关联的 ids，不使用继承关联冒充重复。
func (s *MediaStore) AttachedTagAssets(ctx context.Context, id string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	return s.q.AttachedTagAssets(ctx, sqlcgen.AttachedTagAssetsParams{ID: id, Ids: ids})
}

// AddTagAssets 在 ctx 下为 id 直接关联 ids，空输入无写入，竞争插入冲突仍报错。
func (s *MediaStore) AddTagAssets(ctx context.Context, id string, ids []string, source string) error {
	if len(ids) == 0 {
		return nil
	}
	available, err := s.hasTagSources(ctx)
	if err != nil {
		return err
	}
	if available {
		_, err = s.insertSourcedTags(ctx, []string{id}, ids, source, false)
		return err
	}
	return s.q.AddTagAssets(ctx, sqlcgen.AddTagAssetsParams{ID: id, Ids: ids})
}

// BulkTagAssets 在 ctx 下插入 tags/assets 关系并返回真正新增项的资产，既有关系不计数。
func (s *MediaStore) BulkTagAssets(ctx context.Context, tags, assets []string, source string) ([]string, error) {
	if len(tags) == 0 || len(assets) == 0 {
		return []string{}, nil
	}
	available, err := s.hasTagSources(ctx)
	if err != nil {
		return nil, err
	}
	if available {
		return s.insertSourcedTags(ctx, tags, assets, source, true)
	}
	return s.q.BulkTagAssets(ctx, sqlcgen.BulkTagAssetsParams{TagIds: tags, AssetIds: assets})
}

// RemoveTagAssets 在 ctx 下移除 id 对 ids 的直接引用，不修改媒体本体。
func (s *MediaStore) RemoveTagAssets(ctx context.Context, id string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return s.q.RemoveTagAssets(ctx, sqlcgen.RemoveTagAssetsParams{ID: id, Ids: ids})
}

// RefreshAssetTags 在 ctx 下保存 id 实际关联的标签路径与 EXIF 编辑锁，资产消失时保留原失败而非伪造成功。
func (s *MediaStore) RefreshAssetTags(ctx context.Context, id string) error {
	n, e := s.q.RefreshAssetTags(ctx, id)
	if e != nil {
		return e
	}
	if n == 0 {
		return errors.New("asset for tags no longer exists")
	}
	return nil
}

var _ ports.TagStore = (*MediaStore)(nil)
