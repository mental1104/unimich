package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// 只处理曾有证据的失效照片。临时读失败五分钟后补一次，之后等待源变更或人工复核。
const recheckScope = `
 FROM public.fork_content_index i JOIN public.asset a ON a.id=i."assetId"
 WHERE i."fingerprintVersion"=$1 AND a.type='IMAGE' AND a.status='active'
 AND a."deletedAt" IS NULL AND NOT a."isOffline"
 AND (i.status='changed' OR (i.status='failed' AND i."errorCode" IN ('recheck-source-unreadable','recheck-source-changed')
 AND i."fileSHA256" IS NOT NULL AND i."checkedAt" < now()-interval '5 minutes'))
 AND NOT EXISTS (SELECT 1 FROM public.fork_asset_version v WHERE v."assetId"=a.id AND v.current)`

// RecheckPhotos 以索引状态作为持久待办；多实例共用非阻塞会话锁，读文件不持有事务。
func (s *ContentCatalog) RecheckPhotos(ctx context.Context, files ports.ContentInventoryFiles) (verified, failed int, err error) {
	c, err := s.locks.Acquire(ctx)
	if err != nil {
		return 0, 0, err
	}
	const key = "fork-photo-incremental-recheck-v1"
	var locked bool
	if err = c.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtextextended($1,0))", key).Scan(&locked); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = c.Conn().Close(cleanup)
		c.Release()
		return 0, 0, err
	}
	if !locked {
		c.Release()
		return 0, 0, nil
	}
	lease := ContentSession{connection: c, queries: sqlcgen.New(c), key: key}
	defer func() { err = errors.Join(err, lease.Close()) }()
	rows, err := c.Query(ctx, `SELECT a.id::text`+recheckScope+` ORDER BY i."checkedAt" NULLS FIRST,a.id LIMIT 16`, domain.ContentFingerprintVersion)
	if err != nil {
		return 0, 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, 0, err
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return verified, failed, ctx.Err()
		}
		ok, cause := s.recheckPhoto(ctx, files, id)
		if cause != nil {
			err = errors.Join(err, cause)
		}
		if ok {
			verified++
		} else {
			failed++
		}
	}
	return
}

func (s *ContentCatalog) recheckPhoto(ctx context.Context, files ports.ContentInventoryFiles, id string) (bool, error) {
	source, err := s.InventorySource(ctx, id)
	if err != nil {
		return false, err
	}
	record, err := files.InspectInventory(ctx, source)
	if err != nil {
		return false, err
	}
	// 先锁资产再锁索引。读取期间移动、下线或被其他任务修复的记录不允许覆盖。
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var retry bool
	err = tx.QueryRow(ctx, `SELECT i.status='failed'`+recheckScope+` AND a.id=$2 AND a."updateId"=$3 FOR SHARE OF a FOR UPDATE OF i SKIP LOCKED`, domain.ContentFingerprintVersion, id, source.UpdateID).Scan(&retry)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !retry && (record.Failure == "source-unreadable" || record.Failure == "source-changed") {
		record.Failure = "recheck-" + record.Failure
	}
	stored, err := s.recordInventory(ctx, sqlcgen.New(tx), record)
	if err != nil || !stored {
		return false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	return record.Failure == "", nil
}
