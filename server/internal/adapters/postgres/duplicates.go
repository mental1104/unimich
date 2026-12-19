package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// MergeDuplicateAlbums 在 ctx 下只新增 userID 有 owner/editor 权限的相簿关系；keeper 和 members 已验证归属。
func (s *MediaStore) MergeDuplicateAlbums(ctx context.Context, userID, keeper string, members []string) error {
	return s.q.MergeDuplicateAlbums(ctx, sqlcgen.MergeDuplicateAlbumsParams{UserID: userID, Keeper: keeper, Members: members})
}

// ReplaceDuplicateTags 在 ctx 下过滤 userID 的 ids，并原子替换 keeper 的关联和原 EXIF tags 锁；values 保留源合并值。
func (s *MediaStore) ReplaceDuplicateTags(ctx context.Context, userID, keeper string, ids, values []string) error {
	allowed, e := s.OwnedTagIDs(ctx, userID, ids)
	if e != nil || len(allowed) == 0 {
		return e
	}
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if e = q.ClearDuplicateTags(ctx, keeper); e != nil {
		return e
	}
	if e = q.AddDuplicateTags(ctx, sqlcgen.AddDuplicateTagsParams{Keeper: keeper, Tags: allowed}); e != nil {
		return e
	}
	if e = q.WriteDuplicateEXIFTags(ctx, sqlcgen.WriteDuplicateEXIFTagsParams{Keeper: keeper, Values: values}); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// TrashDuplicateAssets 在 ctx 下更新 userID 的精确 ids；force 只决定 deleted/trashed，不自行删除磁盘。
func (s *MediaStore) TrashDuplicateAssets(ctx context.Context, userID string, ids []string, force bool) error {
	status := sqlcgen.AssetsStatusEnumTrashed
	if force {
		status = sqlcgen.AssetsStatusEnumDeleted
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = s.q.WithTx(tx).TrashDuplicateAssets(ctx, sqlcgen.TrashDuplicateAssetsParams{UserID: userID, Ids: ids, Status: status}); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, rememberBackupDeletion, userID, ids); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// DuplicateGroups 在 ctx 下清理 userID 的单成员组，再加载原 EXIF/标签投影，不读取其他账号数据。
func (s *MediaStore) DuplicateGroups(ctx context.Context, userID string) ([]domain.DuplicateGroup, error) {
	if e := s.q.CleanupOwnedDuplicateSingletons(ctx, userID); e != nil {
		return nil, e
	}
	ids, e := s.q.DuplicateGroupIDs(ctx, userID)
	if e != nil {
		return nil, e
	}
	groups := make([]domain.DuplicateGroup, 0, len(ids))
	for _, id := range ids {
		if id == nil {
			continue
		}
		group, e := s.DuplicateGroup(ctx, userID, *id)
		if e != nil {
			return nil, e
		}
		groups = append(groups, group)
	}
	return groups, nil
}

// OwnedDuplicateIDs 在 ctx 下查 userID/ids 的真实所有权，返回非 nil 去重组 ID。
func (s *MediaStore) OwnedDuplicateIDs(ctx context.Context, userID string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	rows, e := s.q.OwnedDuplicateIDs(ctx, sqlcgen.OwnedDuplicateIDsParams{OwnerId: userID, Column2: ids})
	result := []string{}
	for _, id := range rows {
		if id != nil {
			result = append(result, *id)
		}
	}
	return result, e
}

// DismissDuplicateGroups 在 ctx 下只清空 userID/ids 的分组列，不软删除或移除文件。
func (s *MediaStore) DismissDuplicateGroups(ctx context.Context, userID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return s.q.DismissDuplicateGroups(ctx, sqlcgen.DismissDuplicateGroupsParams{OwnerId: userID, Column2: ids})
}

// DuplicateGroup 在 ctx 下读取 userID/id 的实际成员；不清理 singleton，空组由应用映射 not_found。
func (s *MediaStore) DuplicateGroup(ctx context.Context, userID, id string) (domain.DuplicateGroup, error) {
	rows, e := s.q.DuplicateMembers(ctx, sqlcgen.DuplicateMembersParams{OwnerId: userID, DuplicateId: &id})
	if e != nil {
		return domain.DuplicateGroup{}, e
	}
	group := domain.DuplicateGroup{ID: id, Members: []domain.DuplicateMember{}}
	for _, row := range rows {
		asset := assetReadModel(row.Asset)
		exif, e := s.q.AssetEXIF(ctx, asset.ID)
		if e != nil {
			return domain.DuplicateGroup{}, e
		}
		asset.EXIF = assetEXIFModel(exif)
		tags, e := s.q.StackTags(ctx, asset.ID)
		if e != nil {
			return domain.DuplicateGroup{}, e
		}
		member := domain.DuplicateMember{Asset: asset, CreatedText: row.CreatedText, UpdatedText: row.UpdatedText, FileCreatedText: row.FileCreatedText, FileModifiedText: row.FileModifiedText, LocalText: row.LocalText, Tags: []domain.StackTag{}}
		for _, tag := range tags {
			member.Tags = append(member.Tags, domain.StackTag{Tag: tagDomain(tag.Tag), CreatedText: tag.CreatedText, UpdatedText: tag.UpdatedText})
		}
		group.Members = append(group.Members, member)
	}
	return group, nil
}
