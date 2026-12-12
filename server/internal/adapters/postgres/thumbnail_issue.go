package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// 接入详情仅列明确的空容器。缩略图详情和重试仍要求元数据就绪且产物缺失。
func (s *MediaStore) ThumbnailIssues(ctx context.Context, after string, ids []string, ingest bool) ([]domain.ThumbnailIssue, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id::text,CASE WHEN a.visibility='hidden' THEN a."originalFileName" ELSE a."originalPath" END,coalesce(s.status,'notStarted'),
 CASE WHEN s."errorMessage"='no-media-streams' THEN 'no-media-streams'
 WHEN s."errorMessage" LIKE 'Missing video metadata%' THEN 'Missing video metadata'
 WHEN s."errorMessage" ILIKE '%webp%' THEN 'WebP encoding error'
 WHEN s."errorMessage" ILIKE '%jpeg%' THEN 'JPEG decoding error'
 WHEN s.status='failed' THEN 'Thumbnail generation failed'
 ELSE '' END,coalesce(s.attempts,0),s."startedAt"
 FROM asset a LEFT JOIN asset_job_status j ON j."assetId"=a.id LEFT JOIN asset_exif e ON e."assetId"=a.id
 LEFT JOIN fork_asset_task_status s ON s."assetId"=a.id AND s."taskName"='thumbnail-generation'
 WHERE a."deletedAt" IS NULL AND ($3::boolean OR a.visibility<>'hidden')
 AND a.id > $1::uuid AND ($2::uuid[] IS NULL OR a.id=ANY($2::uuid[]))
 AND (s.status IS NULL OR s.status NOT IN ('queued','running'))
 AND CASE WHEN $3::boolean THEN s.status='skipped' AND s."errorMessage"='no-media-streams'
 ELSE j."assetId" IS NOT NULL AND e."assetId" IS NOT NULL AND (a.thumbhash IS NULL OR NOT EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f.type='preview')
 OR NOT EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f.type='thumbnail')) END
 ORDER BY a.id LIMIT 100`, after, ids, ingest)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []domain.ThumbnailIssue{}
	for rows.Next() {
		var row domain.ThumbnailIssue
		if err = rows.Scan(&row.ID, &row.Path, &row.Status, &row.Reason, &row.Attempts, &row.Last); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}
