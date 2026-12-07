package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// FacesForPersonAsset 在 ctx 下读取原组合中的面孔，复用单脸查看者人物投影；查询错误不能冒充空集合。
func (s *MediaStore) FacesForPersonAsset(ctx context.Context, viewerID, assetID, groupID string) ([]domain.Face, error) {
	ids, e := s.q.PersonAssetFaceIDs(ctx, sqlcgen.PersonAssetFaceIDsParams{AssetId: assetID, PersonGroupId: &groupID})
	if e != nil {
		return nil, e
	}
	out := make([]domain.Face, 0, len(ids))
	for _, id := range ids {
		face, e := s.Face(ctx, viewerID, id)
		if e != nil {
			return nil, e
		}
		out = append(out, face)
	}
	return out, nil
}

// FaceOwner 在 ctx 下验证 viewerID 对 id 的原资产所有权，不引入管理员或相册编辑者绕过。
func (s *MediaStore) FaceOwner(ctx context.Context, viewerID, id string) (bool, error) {
	return s.q.FaceOwner(ctx, sqlcgen.FaceOwnerParams{ViewerID: viewerID, FaceID: id})
}

// faceDomain 将 row 映射为原图框；人物版本由查看者身份另行加载，不直接采纳资产 owner 的名称。
func faceDomain(row sqlcgen.AssetFace) domain.Face {
	return domain.Face{ID: row.ID, AssetID: row.AssetId, GroupID: row.PersonGroupId, Source: string(row.SourceType), Box: domain.FaceBox{ImageWidth: float64(row.ImageWidth), ImageHeight: float64(row.ImageHeight), X1: float64(row.BoundingBoxX1), X2: float64(row.BoundingBoxX2), Y1: float64(row.BoundingBoxY1), Y2: float64(row.BoundingBoxY2)}}
}

// Faces 在 ctx 下按原 X1 顺序读取 assetID，批量补齐 viewerID 的人物版本，避免逐面孔 N+1 查询。
func (s *MediaStore) Faces(ctx context.Context, viewerID, assetID string) ([]domain.Face, error) {
	rows, e := s.q.VisibleAssetFaces(ctx, assetID)
	if e != nil {
		return nil, e
	}
	result := make([]domain.Face, 0, len(rows))
	groups := []string{}
	for _, row := range rows {
		result = append(result, faceDomain(row))
		if row.PersonGroupId != nil {
			groups = append(groups, *row.PersonGroupId)
		}
	}
	if len(groups) == 0 {
		return result, nil
	}
	versions, e := s.q.ReadPersonVersions(ctx, sqlcgen.ReadPersonVersionsParams{OwnerId: viewerID, Column2: groups})
	if e != nil {
		return nil, e
	}
	people := map[string]domain.Person{}
	for _, raw := range versions {
		p, e := decodePerson(raw)
		if e != nil {
			return nil, e
		}
		people[p.ID] = p
	}
	for i := range result {
		if result[i].GroupID != nil {
			if p, ok := people[*result[i].GroupID]; ok {
				result[i].Person = &p
			}
		}
	}
	return result, nil
}

// Face 在 ctx 下加载 id 和 viewerID 的可空人物版本；已软删面孔与完全缺失均返回 ErrNotFound。
func (s *MediaStore) Face(ctx context.Context, viewerID, id string) (domain.Face, error) {
	row, e := s.q.ReadFace(ctx, id)
	if e != nil {
		return domain.Face{}, databaseError(e)
	}
	face := faceDomain(row)
	if face.GroupID != nil {
		p, e := s.Person(ctx, viewerID, *face.GroupID)
		if e != nil && !errors.Is(e, ports.ErrNotFound) {
			return face, e
		}
		if e == nil {
			face.Person = &p
		}
	}
	return face, nil
}

// FaceFrame 在 ctx 下读取 assetID 原始 EXIF 与编辑，不从派生尺寸推断或补写丢失的 EXIF。
func (s *MediaStore) FaceFrame(ctx context.Context, assetID string) (domain.FaceFrame, error) {
	r, e := s.q.FaceFrame(ctx, assetID)
	if e != nil {
		return domain.FaceFrame{}, databaseError(e)
	}
	frame := domain.FaceFrame{Width: r.Width, Height: r.Height, OriginalWidth: r.OriginalWidth, OriginalHeight: r.OriginalHeight, Orientation: r.Orientation, HasEXIF: r.HasExif}
	e = json.Unmarshal(r.Edits, &frame.Edits)
	return frame, e
}

// CreateFace 在 ctx 下保存 assetID/groupID 的手工 box，owner/state 由原资产触发器填充，数据库错误原样返回。
func (s *MediaStore) CreateFace(ctx context.Context, assetID, groupID string, box domain.FaceBox) error {
	return s.q.CreateManualFace(ctx, sqlcgen.CreateManualFaceParams{AssetID: assetID, GroupID: groupID, ImageWidth: int64(box.ImageWidth), ImageHeight: int64(box.ImageHeight), X1: int64(box.X1), X2: int64(box.X2), Y1: int64(box.Y1), Y2: int64(box.Y2)})
}

// ReassignFace 在 ctx 下仅改变 id 的 groupID 归属，不复制面孔或改写原片。
func (s *MediaStore) ReassignFace(ctx context.Context, id, groupID string) error {
	return s.q.MoveFace(ctx, sqlcgen.MoveFaceParams{ID: id, PersonGroupId: &groupID})
}

// FirstPersonFace 在 ctx 下返回 groupID 的首条有效可见面孔，空集合映射为 ErrNotFound。
func (s *MediaStore) FirstPersonFace(ctx context.Context, groupID string) (string, error) {
	id, e := s.q.FirstPersonFace(ctx, &groupID)
	return id, databaseError(e)
}

// DeleteFace 在 ctx 下对 id 使用原软删/强删边界，不自行修复或清理其他人物版本。
func (s *MediaStore) DeleteFace(ctx context.Context, id string, force bool) error {
	if force {
		return s.q.ForceDeleteFace(ctx, id)
	}
	return s.q.SoftDeleteFace(ctx, id)
}
