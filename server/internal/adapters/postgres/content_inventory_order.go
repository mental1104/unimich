package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
)

// PlanOrderedInventory 在 ctx 下只查询排序身份；不读原片，也不排除回收站、离线或失败资产。
// 照片先于视频，各类按拍摄时间倒序；缺失时用导入时间，ID DESC 保证同时间顺序稳定。
// 返回最多五十万项；超限拒绝而非截断，重试重新规划但复用已核验的文件证据。
func (s *ContentCatalog) PlanOrderedInventory(ctx context.Context) ([]domain.ContentInventoryOrder, error) {
	rows, err := s.pool.Query(ctx, `SELECT id::text,type::text FROM public.asset
ORDER BY CASE type::text WHEN 'IMAGE' THEN 0 WHEN 'VIDEO' THEN 1 ELSE 2 END,
COALESCE("fileCreatedAt","createdAt") DESC NULLS LAST,id DESC LIMIT 500001`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ContentInventoryOrder
	for rows.Next() {
		var item domain.ContentInventoryOrder
		if err = rows.Scan(&item.ID, &item.Type); err != nil {
			return nil, err
		}
		out = append(out, item)
		if len(out) > 500000 {
			return nil, errors.New("Ordered inventory exceeds supported size")
		}
	}
	return out, rows.Err()
}

// InventorySource 在 ctx 下按 id 重新取得当前逻辑原片，与 UUID 扫描使用相同的恢复/摘要规则。
// 资产已物理删除时返回查询错误，不能将缺失资产伪装为已覆盖；不修改原片或版本引用。
func (s *ContentCatalog) InventorySource(ctx context.Context, id string) (domain.ContentInventorySource, error) {
	var out domain.ContentInventorySource
	err := s.pool.QueryRow(ctx, `SELECT a.id::text,a."ownerId"::text,a."updateId"::text,
COALESCE(o.path,(SELECT path FROM public.fork_iphone_source_snapshot WHERE "sourceId"=COALESCE(a."backupSourceId",a.id) AND checksum=a."contentChecksum"),a."originalPath")::text,
COALESCE(v."fileSHA1",a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END)::bytea,
COALESCE(v.recovery,a."backupMetadata")::bytea,a."isOffline",
(v.id IS NULL AND a."libraryId" IS NOT NULL AND a."backupChecksum" IS NULL AND a."contentChecksum" IS NULL)::boolean
FROM public.asset a LEFT JOIN public.fork_asset_version v ON v."assetId"=a.id AND v.current
LEFT JOIN public.fork_content_object o ON o.id=v."contentId" WHERE a.id=$1::uuid`, id).Scan(
		&out.ID, &out.UserID, &out.UpdateID, &out.Path, &out.Checksum, &out.Recovery, &out.Offline, &out.InitialChecksum)
	return out, err
}

// PlanPendingInventory 复用覆盖谓词，排除已持久核验的源和有效不可变版本，不读取原片。
// 仅供显式恢复未封存运行；严格全库扫描仍逐一校验实际文件签名。
func (s *ContentCatalog) PlanPendingInventory(ctx context.Context) ([]domain.ContentInventoryOrder, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id::text,a.type::text FROM public.asset a LEFT JOIN public.fork_content_index i ON i."assetId"=a.id AND i."fingerprintVersion"=$1
WHERE (i.status IS DISTINCT FROM 'ready' OR i.signature IS NULL OR coalesce(i.signature::jsonb->>'file','')='' OR a."isOffline" OR octet_length(i."fileSHA256") IS DISTINCT FROM 32
 OR (i.signature::jsonb ->> 'path') IS DISTINCT FROM COALESCE((SELECT path FROM public.fork_iphone_source_snapshot WHERE "sourceId"=COALESCE(a."backupSourceId",a.id) AND checksum=a."contentChecksum"),a."originalPath")
 OR (COALESCE(a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END) IS NOT NULL
 AND i."fileSHA1" IS DISTINCT FROM COALESCE(a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END)))
AND NOT EXISTS (SELECT 1 FROM public.fork_asset_version v JOIN public.fork_content_object o ON o.id=v."contentId" WHERE v."assetId"=a.id AND v.current AND o.state='ready' AND o."fingerprintVersion"=$1)
ORDER BY CASE a.type::text WHEN 'IMAGE' THEN 0 WHEN 'VIDEO' THEN 1 ELSE 2 END, COALESCE(a."fileCreatedAt",a."createdAt") DESC NULLS LAST,a.id DESC LIMIT 500001`, domain.ContentFingerprintVersion)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ContentInventoryOrder
	for rows.Next() {
		var item domain.ContentInventoryOrder
		if err = rows.Scan(&item.ID, &item.Type); err != nil {
			return nil, err
		}
		out = append(out, item)
		if len(out) > 500000 {
			return nil, errors.New("Pending inventory exceeds supported size")
		}
	}
	return out, rows.Err()
}

// DateInventory 将自动核验限制在接入生效点之后的新资产，以及确有写回回执的历史失效指纹。
type DateInventory struct {
	*ContentCatalog
	Since time.Time
}

// PlanPendingInventory 每批重新检查当前状态。已核验、失败、离线、不可变版本均不自动重算。
func (s DateInventory) PlanPendingInventory(ctx context.Context) ([]domain.ContentInventoryOrder, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id::text,a.type::text FROM asset a
 LEFT JOIN fork_content_index i ON i."assetId"=a.id AND i."fingerprintVersion"=$1
 LEFT JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='timeline-date-freeze'
 WHERE a."deletedAt" IS NULL AND NOT a."isOffline"
 AND (i.status='changed' OR i."assetId" IS NULL)
 AND ((a."createdAt">=$2 AND (a.type='VIDEO' OR (a.type='IMAGE' AND t.status IN ('completed','skipped'))))
 OR (a.type='IMAGE' AND i.status='changed' AND t.status='completed' AND EXISTS (
 SELECT 1 FROM asset_metadata m WHERE m."assetId"=a.id AND m.key='fork.timeline-date-freeze'
 AND m.value->>'phase'='embedded' AND m.value#>>'{plan,afterChecksum}'=encode(a."contentChecksum",'hex'))))
 AND NOT EXISTS(SELECT 1 FROM fork_asset_version v WHERE v."assetId"=a.id AND v.current)
 ORDER BY coalesce(t."completedAt",a."createdAt"),a.id LIMIT 128`, domain.ContentFingerprintVersion, s.Since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var plan []domain.ContentInventoryOrder
	for rows.Next() {
		var item domain.ContentInventoryOrder
		if err = rows.Scan(&item.ID, &item.Type); err != nil {
			return nil, err
		}
		plan = append(plan, item)
	}
	return plan, rows.Err()
}
