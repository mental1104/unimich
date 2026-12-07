package postgres

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"time"
)

// OwnedStackIDs 在 ctx 下查询 userID 拥有的 ids，空数组不访问数据库。
func (s *MediaStore) OwnedStackIDs(ctx context.Context, userID string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	return s.q.OwnedStackIDs(ctx, sqlcgen.OwnedStackIDsParams{UserID: userID, Ids: ids})
}

// loadStack 在 ctx 下以 q 的连接/事务加载 id，tags 决定是否加载嵌套标签；不加载 owner、人物、任务或嵌套 stack。
func loadStack(ctx context.Context, q *sqlcgen.Queries, id string, tags bool) (domain.StackView, error) {
	row, e := q.StackByID(ctx, id)
	if e != nil {
		return domain.StackView{}, databaseError(e)
	}
	result := domain.StackView{ID: row.ID, PrimaryID: row.PrimaryAssetId, TagsLoaded: tags, Members: []domain.StackMember{}}
	rows, e := q.StackMembers(ctx, &id)
	if e != nil {
		return result, e
	}
	for _, row := range rows {
		asset := assetReadModel(row.Asset)
		exif, e := q.AssetEXIF(ctx, asset.ID)
		if e != nil {
			return result, e
		}
		asset.EXIF = assetEXIFModel(exif)
		member := domain.StackMember{Asset: asset, CreatedText: row.CreatedText, UpdatedText: row.UpdatedText, FileCreatedText: row.FileCreatedText, FileModifiedText: row.FileModifiedText, LocalText: row.LocalText}
		if tags {
			tagRows, e := q.StackTags(ctx, asset.ID)
			if e != nil {
				return result, e
			}
			member.Tags = make([]domain.StackTag, 0, len(tagRows))
			for _, t := range tagRows {
				member.Tags = append(member.Tags, domain.StackTag{Tag: tagDomain(t.Tag), CreatedText: t.CreatedText, UpdatedText: t.UpdatedText})
			}
		}
		result.Members = append(result.Members, member)
	}
	return result, nil
}

// Stack 在 ctx 下读取 id，并按 tags 区分原详情/创建响应的关联形状。
func (s *MediaStore) Stack(ctx context.Context, id string, tags bool) (domain.StackView, error) {
	return loadStack(ctx, s.q, id, tags)
}

// SearchStacks 在 ctx 下查询 userID 和可选 primary，再按原默认可见性加载成员；没有人为增加 PIN 过滤。
func (s *MediaStore) SearchStacks(ctx context.Context, userID string, primary *string) ([]domain.StackView, error) {
	ids, e := s.q.SearchStackIDs(ctx, sqlcgen.SearchStackIDsParams{UserID: userID, ByPrimary: primary != nil, PrimaryID: primary})
	if e != nil {
		return nil, e
	}
	result := make([]domain.StackView, 0, len(ids))
	for _, id := range ids {
		view, e := loadStack(ctx, s.q, id, false)
		if e != nil {
			return nil, e
		}
		result = append(result, view)
	}
	return result, nil
}

// CreateStack 在 ctx 下按原主图规则为 userID 合并 ids；先删被合并组再建新组和转移成员，全部写入共用事务。
func (s *MediaStore) CreateStack(ctx context.Context, userID string, ids []string) (domain.StackView, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return domain.StackView{}, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	old, e := q.MergeCandidateStacks(ctx, sqlcgen.MergeCandidateStacksParams{UserID: userID, Ids: ids})
	if e != nil {
		return domain.StackView{}, e
	}
	all := append([]string{}, ids...)
	if len(old) > 0 {
		children, e := q.MergeCandidateAssets(ctx, old)
		if e != nil {
			return domain.StackView{}, e
		}
		all = append(all, children...)
		if e = q.DeleteStacks(ctx, old); e != nil {
			return domain.StackView{}, e
		}
	}
	id, e := q.CreateStack(ctx, sqlcgen.CreateStackParams{OwnerId: userID, PrimaryAssetId: ids[0]})
	if e != nil {
		return domain.StackView{}, e
	}
	if e = q.AssignStackMembers(ctx, sqlcgen.AssignStackMembersParams{StackID: &id, UpdatedAt: time.Now().UTC().Truncate(time.Millisecond), Ids: all}); e != nil {
		return domain.StackView{}, e
	}
	view, e := loadStack(ctx, q, id, false)
	if e != nil {
		return domain.StackView{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return domain.StackView{}, e
	}
	return view, nil
}

// UpdateStack 在 ctx 下保存 id 与可选 primary，返回含标签详情；不修改资产的收藏、日期或文件。
func (s *MediaStore) UpdateStack(ctx context.Context, id string, primary *string) (domain.StackView, error) {
	if e := s.q.UpdateStackPrimary(ctx, sqlcgen.UpdateStackPrimaryParams{ID: id, PrimaryID: primary}); e != nil {
		return domain.StackView{}, e
	}
	return loadStack(ctx, s.q, id, true)
}

// DeleteStacks 在 ctx 下解散 ids，媒体引用由原 FK 置空；空批次保留原 Kysely 空 IN 的 500 而不执行错误 SQL。
func (s *MediaStore) DeleteStacks(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return errors.New("empty bulk stack deletion")
	}
	return s.q.DeleteStacks(ctx, ids)
}

// StackMembership 在 ctx 下读取 assetID 的实际归属，包括隐藏/回收站成员；资源不存在返回 ErrNotFound。
func (s *MediaStore) StackMembership(ctx context.Context, assetID string) (domain.StackMembership, error) {
	row, e := s.q.StackMembership(ctx, assetID)
	return domain.StackMembership{StackID: row.StackId, PrimaryID: row.PrimaryAssetId}, databaseError(e)
}

// RemoveStackMember 在 ctx 下清空 assetID 的引用，不自动解散只剩一张照片的堆叠。
func (s *MediaStore) RemoveStackMember(ctx context.Context, assetID string) error {
	return s.q.RemoveStackMember(ctx, assetID)
}

var _ ports.StackStore = (*MediaStore)(nil)
