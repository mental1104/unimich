package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// MobileChanges 复用同步协议的 UUIDv7 游标与索引。每个分支先限量，再按统一版本顺序交付。
// 只读已提交的资产、EXIF 和删除审计，不等待媒体处理作业或修改客户端同步检查点。
func (s *MediaStore) MobileChanges(ctx context.Context, after string) ([]domain.MobileChange, string, error) {
	var floor, upper string
	err := s.pool.QueryRow(ctx, `SELECT public.immich_uuid_v7(now()-interval '5 seconds'),public.immich_uuid_v7(now()-interval '1 millisecond')`).Scan(&floor, &upper)
	if err != nil {
		return nil, after, err
	}
	if after == "" {
		after = floor
	}
	rows, err := s.pool.Query(ctx, `SELECT * FROM (
 (SELECT "updateId" AS revision,"ownerId",id,to_char("localDateTime" AT TIME ZONE 'UTC','YYYY-MM') AS month FROM asset
 WHERE "updateId">$1 AND "updateId"<$2 ORDER BY "updateId" LIMIT 256)
 UNION ALL
 (SELECT e."updateId",a."ownerId",a.id,to_char(a."localDateTime" AT TIME ZONE 'UTC','YYYY-MM')
 FROM (SELECT "updateId","assetId" FROM asset_exif WHERE "updateId">$1 AND "updateId"<$2 ORDER BY "updateId" LIMIT 256) e
 JOIN asset a ON a.id=e."assetId")
 UNION ALL
 (SELECT id,"ownerId","assetId",'' FROM asset_audit WHERE id>$1 AND id<$2 ORDER BY id LIMIT 256)
 ) changes ORDER BY revision LIMIT 256`, after, upper)
	if err != nil {
		return nil, after, err
	}
	defer rows.Close()
	var result []domain.MobileChange
	for rows.Next() {
		var c domain.MobileChange
		if err := rows.Scan(&c.Revision, &c.Owner, &c.ID, &c.Month); err != nil {
			return nil, after, err
		}
		result = append(result, c)
	}
	return result, floor, rows.Err()
}
