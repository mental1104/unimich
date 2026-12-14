package postgres

import (
	"context"

	"github.com/mental1104/immich/server/internal/domain"
)

// FramingVersions 按当前光圈和快门复核旧快照。版本仅跟随图像及预览变化，补回 EXIF 后可沿用纠错。
func (s *MediaStore) FramingVersions(ctx context.Context, owner string, ids []string) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id::text,
 md5(encode(a.checksum,'hex') || ':' || a."isEdited"::text || ':' || coalesce(f."updateId"::text,'')),
 coalesce(ex."fNumber"::text,''),coalesce(btrim(ex."exposureTime", E' \t\n\r'),'')
 FROM asset a JOIN asset_exif ex ON ex."assetId"=a.id
 LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='preview' AND f."isEdited"=a."isEdited"
 WHERE a."ownerId"=$1 AND a.id=ANY($2::uuid[]) AND a.type='IMAGE'
 AND a.visibility='timeline' AND a.status='active' AND a."deletedAt" IS NULL AND NOT a."isOffline"`, owner, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := make(map[string]string, len(ids))
	for rows.Next() {
		var id, version, aperture, shutter string
		if err = rows.Scan(&id, &version, &aperture, &shutter); err != nil {
			return nil, err
		}
		if domain.HasCaptureExposure(aperture, shutter) {
			versions[id] = version
		}
	}
	return versions, rows.Err()
}
