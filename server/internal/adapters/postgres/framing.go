package postgres

import "context"

// FramingVersions 仅跟随图像及其显示预览变化，收藏、改时不应清除拍摄纠错。
func (s *MediaStore) FramingVersions(ctx context.Context, owner string, ids []string) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id::text,
 md5(encode(a.checksum,'hex') || ':' || a."isEdited"::text || ':' || coalesce(f."updateId"::text,''))
 FROM asset a LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='preview' AND f."isEdited"=a."isEdited"
 WHERE a."ownerId"=$1 AND a.id=ANY($2::uuid[]) AND a.type='IMAGE'
 AND a.visibility='timeline' AND a.status='active' AND a."deletedAt" IS NULL AND NOT a."isOffline"`, owner, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := make(map[string]string, len(ids))
	for rows.Next() {
		var id, version string
		if err = rows.Scan(&id, &version); err != nil {
			return nil, err
		}
		versions[id] = version
	}
	return versions, rows.Err()
}
