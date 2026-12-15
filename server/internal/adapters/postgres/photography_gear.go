package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/ports"
)

const gearKey = "fork-photography-gear-v1"

func (s *MediaStore) Gear(ctx context.Context, user string) (ports.Gear, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT value FROM user_metadata WHERE "userId"=$1 AND key=$2`, user, gearKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return ports.Gear{Cameras: []ports.Camera{}}, nil
	}
	if err != nil {
		return ports.Gear{}, err
	}
	var gear ports.Gear
	err = json.Unmarshal(raw, &gear)
	return gear, err
}

// 首次登记与之后的修改都做版本检查，避免不同设备互相覆盖。
func (s *MediaStore) ReplaceGear(ctx context.Context, user, revision string, gear ports.Gear) (bool, error) {
	raw, err := json.Marshal(gear)
	if err != nil {
		return false, err
	}
	query := `UPDATE user_metadata SET value=$3::jsonb WHERE "userId"=$1 AND key=$2 AND value->>'revision'=$4`
	args := []any{user, gearKey, raw, revision}
	if revision == "" {
		query = `INSERT INTO user_metadata ("userId",key,value) VALUES ($1,$2,$3::jsonb) ON CONFLICT ("userId",key) DO NOTHING`
		args = args[:3]
	}
	result, err := s.pool.Exec(ctx, query, args...)
	return result.RowsAffected() == 1, err
}

func (s *MediaStore) RegisteredOwners(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT "userId"::text FROM user_metadata WHERE key=$1 AND jsonb_array_length(value->'cameras')>0`, gearKey)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// 行版本包括 EXIF、收藏、可见性和预览；模型更换导致原组与新组同时失效。
func (s *MediaStore) ResearchStamps(ctx context.Context, user string, models []string) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT btrim(concat_ws(' ',ex.make,ex.model)),count(*)::text||':'||
 bit_xor(hashtextextended(concat_ws(':',a.id,a.xmin,ex.xmin,c.xmin,f.xmin,f."updateId"),0))::text
 FROM asset a JOIN asset_exif ex ON ex."assetId"=a.id
 LEFT JOIN fork_asset_capture c ON c.asset_id=a.id
 LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='preview' AND f."isEdited"=a."isEdited"
 WHERE a."ownerId"=$1 AND a.type='IMAGE' AND a.visibility='timeline' AND a.status='active'
 AND a."deletedAt" IS NULL AND NOT a."isOffline" AND nullif(btrim(ex.model),'') IS NOT NULL
 AND btrim(concat_ws(' ',ex.make,ex.model))=ANY($2::text[]) GROUP BY 1`, user, models)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stamps := map[string]string{}
	for rows.Next() {
		var model, key string
		if err = rows.Scan(&model, &key); err != nil {
			return nil, err
		}
		stamps[model] = key
	}
	return stamps, rows.Err()
}
