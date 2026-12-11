package postgres

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"strings"
)

// PlanContentIndex 通过 UUID 索引一次生成每百条一个的范围，规划阶段不加载原片和恢复配方。
// ctx 取消终止查询，超过当前安全计划上限时拒绝，不能静默遗漏尾部资产。
func (s *ContentCatalog) PlanContentIndex(ctx context.Context) ([]domain.ContentIndexRange, error) {
	rows, err := s.pool.Query(ctx, `SELECT max(id::text) FROM (SELECT id,row_number() OVER(ORDER BY id) AS n FROM asset) a GROUP BY ((n-1)/100) ORDER BY max(id::text)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ContentIndexRange
	after := "00000000-0000-0000-0000-000000000000"
	for rows.Next() {
		var through string
		if err = rows.Scan(&through); err != nil {
			return nil, err
		}
		out = append(out, domain.ContentIndexRange{After: after, Through: through})
		after = through
		if len(out) > 5000 {
			return nil, errors.New("Inventory plan exceeds supported size")
		}
	}
	return out, rows.Err()
}

// ContentIndexCounts 查询当前有效文件身份与失败状态；元数据 updateId 变化不单独作废指纹。
// 身份变更由已发布的延迟触发器把状态标记 changed，完整 SHA-1 再次核对避免旧证据混入。
func (s *ContentCatalog) ContentIndexCounts(ctx context.Context) (domain.ContentIndexCounts, error) {
	var out domain.ContentIndexCounts
	err := s.pool.QueryRow(ctx, `WITH coverage AS (
 SELECT a."isOffline",i.status,
 EXISTS(SELECT 1 FROM fork_asset_version v JOIN fork_content_object o ON o.id=v."contentId" WHERE v."assetId"=a.id AND v.current AND o.state='ready') OR
 (NOT a."isOffline" AND i.status='ready' AND i.signature IS NOT NULL AND i."fileSHA1" IS NOT NULL AND i."fileSHA256" IS NOT NULL AND
 (i.signature::jsonb->>'path')=COALESCE((SELECT path FROM fork_iphone_source_snapshot WHERE "sourceId"=COALESCE(a."backupSourceId",a.id) AND checksum=a."contentChecksum"),a."originalPath") AND
 (COALESCE(a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END) IS NULL OR i."fileSHA1"=COALESCE(a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END))) AS ready
 FROM asset a LEFT JOIN fork_content_index i ON i."assetId"=a.id AND i."fingerprintVersion"=1
) SELECT count(*),count(*) FILTER(WHERE ready),count(*) FILTER(WHERE status='failed' AND NOT coalesce(ready,false)),
 count(*) FILTER(WHERE NOT coalesce(ready,false)),count(*) FILTER(WHERE "isOffline"),
 coalesce((SELECT ready FROM fork_content_catalog WHERE "fingerprintVersion"=1),false) FROM coverage`).Scan(&out.Total, &out.Ready, &out.Failed, &out.Pending, &out.Offline, &out.Sealed)
	if err != nil {
		return out, err
	}
	out.Media = map[string]domain.ContentMediaCoverage{}
	for key, kind := range map[string]string{"photos": "IMAGE", "videos": "VIDEO"} {
		var coverage domain.ContentMediaCoverage
		if err = s.pool.QueryRow(ctx, `SELECT count(*) FROM asset WHERE type::text=$1 AND status='active' AND "deletedAt" IS NULL`, kind).Scan(&coverage.Total); err != nil {
			return out, err
		}
		coverage.Pending, err = sqlcgen.New(s.pool).MediaInventoryPendingCount(ctx, sqlcgen.MediaInventoryPendingCountParams{FingerprintVersion: domain.ContentFingerprintVersion, MediaType: kind})
		if err != nil {
			return out, err
		}
		coverage.Ready = coverage.Total - coverage.Pending
		coverage.Verified = coverage.Pending == 0
		out.Media[key] = coverage
	}
	out.Failures = []domain.ContentIndexFailure{}
	rows, err := s.pool.Query(ctx, `SELECT "assetId"::text,coalesce("errorCode",'verification-failed') FROM fork_content_index WHERE "fingerprintVersion"=1 AND status='failed' ORDER BY "checkedAt" DESC LIMIT 20`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var failure domain.ContentIndexFailure
		if err = rows.Scan(&failure.AssetID, &failure.Code); err != nil {
			return out, err
		}
		out.Failures = append(out.Failures, failure)
	}
	return out, rows.Err()
}

// ContentIndexSignature 在 ctx 下同时核对源版本、完整摘要和真实文件签名；不可变版本可直接复用。
func (s *ContentCatalog) ContentIndexSignature(ctx context.Context, source domain.ContentInventorySource, signature string) (bool, error) {
	var valid bool
	filesystem, suffix := "", ""
	if strings.HasPrefix(source.Filesystem, "fs1:") && len(strings.Split(signature, ":")) == 5 {
		filesystem = source.Filesystem
		_, suffix, _ = strings.Cut(signature, ":")
	}
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fork_asset_version v JOIN fork_content_object o ON o.id=v."contentId" WHERE v."assetId"=$1 AND v.current AND o.state='ready') OR EXISTS(
 SELECT 1 FROM fork_content_index i JOIN asset a ON a.id=i."assetId" WHERE a.id=$1 AND a."updateId"=$4 AND i."fingerprintVersion"=1 AND i.status='ready'
 AND i.signature::jsonb->>'path'=$2 AND (i.signature::jsonb->>'file'=$3 OR ($6::text<>'' AND i.signature::jsonb->>'filesystem'=$6 AND i.signature::jsonb->>'file' ~ '^[0-9]+:[0-9]+:[0-9]+:-?[0-9]+:-?[0-9]+$' AND substring(i.signature::jsonb->>'file' FROM position(':' IN i.signature::jsonb->>'file')+1)=$7))
 AND ($5::bytea IS NULL OR i."fileSHA1"=$5::bytea) AND octet_length(i."fileSHA256")=32)`, source.ID, source.Path, signature, source.UpdateID, source.Checksum, filesystem, suffix).Scan(&valid)
	return valid, err
}
