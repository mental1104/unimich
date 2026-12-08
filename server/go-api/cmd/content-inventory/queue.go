package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/go-api/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres"
	"github.com/mental1104/immich/server/go-api/internal/adapters/storage"
	"github.com/mental1104/immich/server/go-api/internal/application"
	"github.com/mental1104/immich/server/go-api/internal/config"
)

// queueCommand 在显式 --enqueue/--worker 等运维命令下访问独立队列；不挂在上传调用链。
// limit>0 是仅交验样本，limit=0 才计划全库；计划本身不读取照片，也不打开写入开关。
func queueCommand(ctx context.Context, pool *pgxpool.Pool, cfg config.Config) error {
	q, err := jobqueue.NewContentIndexQueue(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return err
	}
	defer q.Close()
	var result any
	switch os.Args[1] {
	case "--pause":
		err = q.Pause(ctx)
	case "--resume":
		err = q.Resume(ctx)
	case "--status":
		result, err = q.Status(ctx, os.Args[2])
	case "--retry":
		err = q.Retry(ctx, os.Args[2])
	case "--enqueue":
		limit, e := strconv.Atoi(os.Args[2])
		if e != nil || limit < 0 || limit > 500000 {
			return errors.New("Invalid inventory limit")
		}
		var batches []jobqueue.ContentIndexBatch
		after := "00000000-0000-0000-0000-000000000000"
		count := 0
		for {
			size := 100
			if limit > 0 && limit-count < size {
				size = limit - count
			}
			if size == 0 {
				break
			}
			rows, e := pool.Query(ctx, `SELECT id::text FROM public.asset WHERE id>$1::uuid ORDER BY id LIMIT $2`, after, size)
			if e != nil {
				return e
			}
			through := after
			for rows.Next() {
				if e = rows.Scan(&through); e != nil {
					rows.Close()
					return e
				}
				count++
			}
			e = rows.Err()
			rows.Close()
			if e != nil {
				return e
			}
			if through == after {
				break
			}
			batches = append(batches, jobqueue.ContentIndexBatch{After: after, Through: through})
			after = through
		}
		var nonce [16]byte
		if _, err = rand.Read(nonce[:]); err != nil {
			return err
		}
		id, e := q.Add(ctx, hex.EncodeToString(nonce[:]), batches, limit > 0)
		err = e
		result = struct {
			RunID           string
			Assets, Batches int
			Sample          bool
		}{id, count, len(batches), limit > 0}
	case "--worker":
		files, e := storage.NewContentFiles(cfg.MediaLocation)
		if e != nil {
			return e
		}
		defer files.Close()
		catalog := postgres.NewContentCatalog(pool)
		err = q.Run(ctx, func(ctx context.Context, phase string, b jobqueue.ContentIndexBatch, checkpoint func(any) error) (any, error) {
			started := time.Now()
			var summary application.ContentInventorySummary
			switch phase {
			case "scan":
				if b.After == "" || b.Through <= b.After {
					return nil, errors.New("Invalid inventory range")
				}
				after := b.After
				for after < b.Through {
					page, e := catalog.InventorySources(ctx, after, 100)
					if e != nil {
						return nil, e
					}
					if len(page) == 0 {
						break
					}
					for _, source := range page {
						if source.ID > b.Through {
							break
						}
						record, e := files.InspectInventory(ctx, source)
						if e != nil {
							return nil, e
						}
						stored, e := catalog.RecordInventory(ctx, record)
						if e != nil {
							return nil, e
						}
						summary.Scanned++
						if !stored {
							summary.Changed++
						} else if record.Failure != "" {
							summary.Failed++
						} else {
							summary.Verified++
						}
						after = source.ID
						if e = checkpoint(struct {
							Summary   application.ContentInventorySummary
							ElapsedMS int64
						}{summary, time.Since(started).Milliseconds()}); e != nil {
							return nil, e
						}
					}
					if page[len(page)-1].ID > b.Through {
						break
					}
				}
				if summary.Failed+summary.Changed > 0 {
					return summary, errors.New("Inventory batch has unresolved files")
				}
			case "coverage":
				// 样本依赖树只证明各样本批次成功，绝不运行全库验证或封存。
				if !b.Sample {
					if e := verifyInventoryCoverage(ctx, pool, catalog, files, checkpoint); e != nil {
						return nil, e
					}
				}
			case "finish":
				// 完成证据不自动 --seal，更不修改 API 的全局存储启用配置。
				return struct{ Sample, Verified, RequiresExplicitSeal bool }{b.Sample, true, !b.Sample}, nil
			default:
				return nil, errors.New("Unknown inventory phase")
			}
			return summary, nil
		})
	default:
		return errors.New("Unknown inventory queue command")
	}
	if err != nil {
		return err
	}
	if result == nil {
		result = struct{ Accepted bool }{true}
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

// verifyInventoryCoverage 检查每条未绑定资产的真实文件签名与索引；遇到失败就阻止父节点完成。
// 不重新读取全部文件字节；inode/时间/大小变化必须新建回填任务重算，不把未知源当作不存在。
func verifyInventoryCoverage(ctx context.Context, pool *pgxpool.Pool, catalog *postgres.ContentCatalog, files *storage.ContentFiles, checkpoint func(any) error) error {
	after := "00000000-0000-0000-0000-000000000000"
	count := 0
	for {
		page, err := catalog.InventorySources(ctx, after, 100)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			break
		}
		for _, source := range page {
			var bound bool
			if err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM public.fork_asset_version v JOIN public.fork_content_object o ON o.id=v."contentId" WHERE v."assetId"=$1 AND v.current AND o.state='ready')`, source.ID).Scan(&bound); err != nil {
				return err
			}
			if !bound {
				signature, e := files.InventorySignature(ctx, source)
				if e != nil {
					return errors.New("Inventory source changed")
				}
				var valid bool
				if err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM public.fork_content_index WHERE "assetId"=$1 AND "fingerprintVersion"=1 AND status='ready' AND signature::jsonb->>'path'=$2 AND signature::jsonb->>'file'=$3)`, source.ID, source.Path, signature).Scan(&valid); err != nil {
					return err
				}
				if !valid {
					return errors.New("Inventory coverage incomplete")
				}
			}
			count++
			after = source.ID
		}
		if err = checkpoint(struct{ Checked int }{count}); err != nil {
			return err
		}
	}
	pending, err := catalog.InventoryPendingCount(ctx)
	if err != nil {
		return err
	}
	if pending != 0 {
		return fmt.Errorf("Inventory has %d unresolved assets", pending)
	}
	return nil
}
