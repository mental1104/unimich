package app

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"io"
	"os"
	"path/filepath"
)

// useWorkerContentReader 在 ctx 下为 files 接入已存在的内容表；location 是既有媒体根目录。
// 与写入开关独立，确保停用新上传后旧版本仍可读；返回对象由 worker 排空后关闭，无表时返回 nil。
func useWorkerContentReader(ctx context.Context, pool *pgxpool.Pool, files *storage.MediaFiles, location string) (io.Closer, error) {
	var installed bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.fork_content_object') IS NOT NULL`).Scan(&installed); err != nil {
		return nil, err
	}
	if !installed {
		return nil, nil
	}
	root := filepath.Join(location, "fork-content")
	if err := os.MkdirAll(root, 0750); err != nil {
		return nil, err
	}
	objects, err := storage.NewContentFiles(root)
	if err != nil {
		return nil, err
	}
	files.UseContentReader(postgres.NewContentCatalog(pool), objects)
	return objects, nil
}
