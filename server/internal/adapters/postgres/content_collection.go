package postgres

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
)

// UnreferencedObjects 只返回无任何历史/回收站版本引用的目录对象；调用方仍须取得指纹锁复核。
func (s *ContentCatalog) UnreferencedObjects(ctx context.Context, limit int) ([]domain.ContentObject, error) {
	if limit < 1 || limit > 128 {
		return nil, errors.New("Invalid content collection limit")
	}
	rows, err := s.pool.Query(ctx, `SELECT id,path,state,"fingerprintVersion",kind,format,fingerprint FROM fork_content_object o WHERE NOT EXISTS(SELECT 1 FROM fork_asset_version v WHERE v."contentId"=o.id) ORDER BY (state='deleting') DESC,"createdAt",id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ContentObject
	for rows.Next() {
		var object domain.ContentObject
		if err = rows.Scan(&object.ID, &object.Path, &object.State, &object.Evidence.Version, &object.Evidence.Kind, &object.Evidence.Format, &object.Evidence.Fingerprint); err != nil {
			return nil, err
		}
		out = append(out, object)
	}
	return out, rows.Err()
}
