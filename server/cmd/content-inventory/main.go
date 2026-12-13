// content-inventory 显式核验既有图库并写入新增索引表；不会迁移、开门禁、改原片或创建版本引用。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
)

// main 只接受显式 --scan；输出不含资产 ID、源路径或 EXIF，失败不回显数据库连接信息。
func main() {
	valid := len(os.Args) == 2 && (os.Args[1] == "--scan" || os.Args[1] == "--seal" || os.Args[1] == "--worker" || os.Args[1] == "--pause" || os.Args[1] == "--resume" || os.Args[1] == "--start" || os.Args[1] == "--healthcheck") || len(os.Args) == 3 && (os.Args[1] == "--audit" || os.Args[1] == "--enqueue" || os.Args[1] == "--status" || os.Args[1] == "--retry" || os.Args[1] == "--refresh-photo")
	if !valid {
		fmt.Fprintln(os.Stderr, "Usage: content-inventory --scan|--seal|--audit PATH|--enqueue LIMIT|--start|--worker|--healthcheck|--pause|--resume|--status ID|--retry ID|--refresh-photo ID")
		os.Exit(1)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	summary, err := run(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Content inventory stopped; coverage is incomplete")
		os.Exit(1)
	}
	if os.Args[1] != "--scan" && os.Args[1] != "--seal" && os.Args[1] != "--audit" && os.Args[1] != "--refresh-photo" {
		return
	}
	if err = json.NewEncoder(os.Stdout).Encode(summary); err != nil {
		os.Exit(1)
	}
	if summary.Pending != 0 || summary.Failed != 0 || summary.Changed != 0 {
		os.Exit(2)
	}
}

// run 使用原 DB_* 配置连接现有数据库；先验证新增结构存在，再取独占扫描锁并顺序读取原片。
// ctx 取消立即停止，新进程可重新核验；扫描锁与数据库资源都由本函数释放。
func run(ctx context.Context) (application.ContentInventorySummary, error) {
	var empty application.ContentInventorySummary
	cfg, err := config.Load()
	if err != nil {
		return empty, errors.New("Invalid inventory configuration")
	}
	pg, err := pgxpool.ParseConfig("")
	if err != nil {
		return empty, errors.New("Invalid database configuration")
	}
	pg.ConnConfig.Host, pg.ConnConfig.Port = cfg.DBHost, cfg.DBPort
	pg.ConnConfig.User, pg.ConnConfig.Password, pg.ConnConfig.Database = cfg.DBUser, cfg.DBPassword, cfg.DBName
	pg.ConnConfig.TLSConfig, pg.ConnConfig.Fallbacks = nil, nil
	pg.ConnConfig.ConnectTimeout = 10 * time.Second
	pg.MaxConns = 2
	if os.Args[1] == "--audit" {
		pg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	}
	pool, err := pgxpool.NewWithConfig(ctx, pg)
	if err != nil {
		return empty, errors.New("Database unavailable")
	}
	defer pool.Close()
	if os.Args[1] == "--refresh-photo" {
		return refreshPhoto(ctx, pool, cfg.MediaLocation, os.Args[2])
	}
	if os.Args[1] != "--scan" && os.Args[1] != "--seal" && os.Args[1] != "--audit" {
		return empty, queueCommand(ctx, pool, cfg)
	}
	if os.Args[1] == "--audit" {
		return audit(ctx, pool, cfg.MediaLocation, os.Args[2])
	}
	connection, err := pool.Acquire(ctx)
	if err != nil {
		return empty, errors.New("Database unavailable")
	}
	// 直接关闭持锁连接再归还池，避免取消时将会话锁带回连接池。
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = connection.Conn().Close(cleanup)
		connection.Release()
	}()
	var installed bool
	if err = connection.QueryRow(ctx, `SELECT to_regclass('public.fork_content_index') IS NOT NULL`).Scan(&installed); err != nil || !installed {
		return empty, errors.New("Content migration required")
	}
	var locked bool
	if err = connection.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended('fork-content-inventory',0))`).Scan(&locked); err != nil || !locked {
		return empty, errors.New("Inventory already running")
	}
	files, err := storage.NewContentFiles(cfg.MediaLocation)
	if err != nil {
		return empty, errors.New("Media root unavailable")
	}
	defer files.Close()
	catalog := postgres.NewContentCatalog(pool)
	summary := empty
	if os.Args[1] == "--scan" {
		summary, err = application.NewContentInventory(catalog, files).Run(ctx)
		if err != nil || summary.Pending != 0 || summary.Changed != 0 || summary.Failed != 0 {
			return summary, err
		}
	}
	err = verifyInventoryCoverage(ctx, pool, catalog, files, func(any) error { return ctx.Err() })
	if err == nil {
		err = catalog.SealInventory(ctx)
	}
	return summary, err
}
