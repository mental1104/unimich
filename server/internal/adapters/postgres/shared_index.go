package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
)

// 相簿成员关系不授予人物权限。只返回另行共享且双方均未隐藏的人物。
// 主题只取模型正式命中的自然风光，不继承所有者的手动标记或历史行为。
const sharedIndexSQL = `SELECT a.id::text,a."ownerId"::text,e.latitude,e.longitude,e.city,e.state,e.country,e.make,e.model,e."lensModel",
 ARRAY(SELECT DISTINCT f."personGroupId"::text FROM asset_face f
 JOIN person_user u ON u."personGroupId"=f."personGroupId" AND u."sharedById"=a."ownerId" AND u."sharedWithId"=$1
 JOIN person p ON p."personGroupId"=u."personGroupId" AND p."ownerId"=a."ownerId" AND NOT p."isHidden"
 WHERE f."assetId"=a.id AND f."deletedAt" IS NULL AND f."isVisible"
 AND NOT EXISTS(SELECT FROM person hidden WHERE hidden."ownerId"=$1 AND hidden."personGroupId"=u."personGroupId" AND hidden."isHidden")),
 ARRAY(SELECT DISTINCT m.term FROM fork_semantic_match m
 JOIN fork_semantic_recipe r ON r.id=m.term AND r.epoch=m.epoch
 JOIN fork_semantic_state st ON st.asset=m.asset AND st.model=$3 AND st.image=a.checksum
 WHERE m.asset=a.id AND m.formal AND m.term=ANY($4::text[]) AND a.type='IMAGE')
 FROM asset a LEFT JOIN asset_exif e ON e."assetId"=a.id
 WHERE a.id=ANY($2::uuid[]) AND a."ownerId"<>$1 AND a."deletedAt" IS NULL AND a.visibility='timeline'
 AND a.status='active' AND a.type IN ('IMAGE','VIDEO')
 AND EXISTS(SELECT FROM album_asset m JOIN album b ON b.id=m."albumId" AND b."deletedAt" IS NULL
 JOIN album_user u ON u."albumId"=b.id AND u."userId"=$1 WHERE m."assetId"=a.id)`

func (s *AlbumStore) SharedIndex(ctx context.Context, user string, ids []string) ([]domain.SharedIndexItem, error) {
	rows, err := s.pool.Query(ctx, sharedIndexSQL, user, ids, domain.SemanticModel, []string{"mountains", "snow_covered_mountains", "forest", "lake", "waterfall", "blue_sky", "sunset", "starry_sky", "milky_way", "moon", "golden_sunlit_snow_peaks"})
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[domain.SharedIndexItem])
}
