package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// mergePersonModel 只转换 row 的合并所需字段，避免把用户管理或面孔向量带入应用层。
func mergePersonModel(row sqlcgen.Person) domain.Person {
	var birthDate *string
	if row.BirthDate.Valid {
		value := row.BirthDate.Time.Format("2006-01-02")
		birthDate = &value
	}
	return domain.Person{ID: row.PersonGroupId, OwnerID: row.OwnerId, Name: row.Name, BirthDate: birthDate, Thumbnail: row.ThumbnailPath, FaceID: row.FaceAssetId}
}

// MergePeopleVersions 在 ctx 下加载 groups 全部 owner 的合并字段，保留原查询未显式排序的行为。
func (s *MediaStore) MergePeopleVersions(ctx context.Context, groups []string) ([]domain.Person, error) {
	rows, e := s.q.MergePeopleVersions(ctx, groups)
	out := make([]domain.Person, 0, len(rows))
	for _, row := range rows {
		out = append(out, mergePersonModel(row))
	}
	return out, e
}

// ReassignPersonFaces 在 ctx 下把 owner/source 的面孔移向 target，已删除面孔也沿用源迁移范围。
func (s *MediaStore) ReassignPersonFaces(ctx context.Context, owner, source, target string) error {
	return s.q.ReassignPersonFaces(ctx, sqlcgen.ReassignPersonFacesParams{Owner: owner, Source: source, Target: target})
}

// MovePersonGroup 在 ctx 的一个事务内迁移 owner/source 面孔和版本到 target；失败回滚两者，保留原缩略图路径。
func (s *MediaStore) MovePersonGroup(ctx context.Context, owner, source, target string) (domain.Person, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return domain.Person{}, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if e = q.ReassignPersonFaces(ctx, sqlcgen.ReassignPersonFacesParams{Owner: owner, Source: source, Target: target}); e != nil {
		return domain.Person{}, e
	}
	row, e := q.ChangePersonGroup(ctx, sqlcgen.ChangePersonGroupParams{OwnerId: owner, PersonGroupId: source, PersonGroupId_2: target})
	if e != nil {
		return domain.Person{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return domain.Person{}, e
	}
	return mergePersonModel(row), nil
}
