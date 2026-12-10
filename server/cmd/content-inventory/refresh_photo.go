package main

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
)

// refreshPhoto 在 ctx 下只重读 id 指定的一张有效照片，将真实检查结果写回索引。
// pool 是既有数据库，root 是媒体根目录；不创建扫描树、不改原片、不封存或开放门禁。
// 返回的单文件统计不宣称全库闭环；视频原任务可以继续执行。
func refreshPhoto(ctx context.Context, pool *pgxpool.Pool, root, id string) (application.ContentInventorySummary, error) {
	var summary application.ContentInventorySummary
	var photo bool
	if err := pool.QueryRow(ctx, `SELECT type='IMAGE' AND status='active' AND "deletedAt" IS NULL FROM public.asset WHERE id=$1::uuid`, id).Scan(&photo); err != nil || !photo {
		return summary, errors.New("Active photo required")
	}
	catalog := postgres.NewContentCatalog(pool)
	source, err := catalog.InventorySource(ctx, id)
	if err != nil {
		return summary, err
	}
	files, err := storage.NewContentFiles(root)
	if err != nil {
		return summary, err
	}
	defer files.Close()
	record, err := files.InspectInventory(ctx, source)
	if err != nil {
		return summary, err
	}
	stored, err := catalog.RecordInventory(ctx, record)
	if err != nil {
		return summary, err
	}
	summary.Scanned = 1
	if !stored {
		summary.Changed = 1
		return summary, nil
	}
	if record.Failure != "" {
		summary.Failed = 1
		return summary, nil
	}
	summary.Verified = 1
	return summary, nil
}
