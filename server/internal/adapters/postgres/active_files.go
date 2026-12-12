package postgres

import "context"

// ID 均来自执行中的作业。人脸识别负载是人脸 ID，需要回查关联资产。
func (s *MediaStore) ActiveFileNames(ctx context.Context, ids []string, faces bool) (map[string]string, error) {
	query := `SELECT id::text,"originalFileName" FROM asset WHERE id=ANY($1::uuid[]) AND "deletedAt" IS NULL`
	if faces {
		query = `SELECT f.id::text,a."originalFileName" FROM asset_face f JOIN asset a ON a.id=f."assetId"
 WHERE f.id=ANY($1::uuid[]) AND f."deletedAt" IS NULL AND a."deletedAt" IS NULL`
	}
	rows, err := s.pool.Query(ctx, query, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := make(map[string]string, len(ids))
	for rows.Next() {
		var id, name string
		if err = rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		names[id] = name
	}
	return names, rows.Err()
}
