package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sync/errgroup"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/contentremote"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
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
	case "--start":
		result, err = application.NewContentIndexAdmin(postgres.NewContentCatalog(pool), q, os.Getenv("IMMICH_FORK_CONTENT_STORAGE_ENABLED") == "true").Command(ctx, "start", "")
	case "--healthcheck":
		var status domain.ContentIndexQueueState
		status, err = q.Overview(ctx)
		if err == nil && !status.WorkerOnline {
			err = errors.New("Content index consumer unavailable")
		}
		return err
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
		if os.Getenv("IMMICH_FORK_CONTENT_INVENTORY_LOW_PRIORITY") == "true" {
			if err = lowerInventoryPriority(); err != nil {
				return err
			}
		}
		files, e := storage.NewContentFiles(cfg.MediaLocation)
		if e != nil {
			return e
		}
		defer files.Close()
		catalog := postgres.NewContentCatalog(pool)
		var remote contentremote.Config
		concurrency := 2
		readConcurrency := 1
		remoteEnabled := os.Getenv("IMMICH_FORK_CONTENT_COMPUTE_ADDRESS") != ""
		if remoteEnabled {
			remote = contentremote.Config{Address: os.Getenv("IMMICH_FORK_CONTENT_COMPUTE_ADDRESS"), User: os.Getenv("IMMICH_FORK_CONTENT_COMPUTE_USER"), KeyFile: os.Getenv("IMMICH_FORK_CONTENT_COMPUTE_KEY"), KnownHosts: os.Getenv("IMMICH_FORK_CONTENT_COMPUTE_KNOWN_HOSTS"), Executable: os.Getenv("IMMICH_FORK_CONTENT_COMPUTE_EXECUTABLE"), Platform: os.Getenv("IMMICH_FORK_CONTENT_COMPUTE_PLATFORM")}
			if err = remote.Validate(); err != nil {
				return err
			}
			concurrency, err = remoteInventoryParallelism(os.Getenv("IMMICH_FORK_CONTENT_COMPUTE_CONCURRENCY"), 2, 16)
			if err != nil {
				return err
			}
			readConcurrency, err = remoteInventoryParallelism(os.Getenv("IMMICH_FORK_CONTENT_COMPUTE_READ_CONCURRENCY"), 1, 4)
			if err != nil {
				return err
			}
			platform := remote.Platform
			if platform == "" {
				platform = "darwin"
			}
			fmt.Fprintf(os.Stderr, "Content inventory remote computation enabled; local computation disabled; platform=%s concurrency=%d read_concurrency=%d\n", platform, concurrency, readConcurrency)
		}
		reads := make(chan struct{}, readConcurrency)
		queueConcurrency := concurrency
		ordered := os.Getenv("IMMICH_FORK_CONTENT_INVENTORY_ORDERED") == "true"
		if ordered {
			// 每个有序 DAG 节点内部并发处理文件；全局一次只运行一个节点，保持阶段依赖。
			queueConcurrency = 1
		}
		var intake *postgres.DateInventory
		if stamp := os.Getenv("IMMICH_FORK_CONTENT_DATE_REFRESH_SINCE"); stamp != "" {
			since, cause := time.Parse(time.RFC3339, stamp)
			if cause != nil || !ordered || !remoteEnabled {
				return errors.New("Date refresh requires ordered remote inventory and an RFC3339 cutoff")
			}
			intake = &postgres.DateInventory{ContentCatalog: catalog, Since: since}
			watch, stop := context.WithCancel(ctx)
			stopped := make(chan struct{})
			defer func() { stop(); <-stopped }()
			go func() {
				defer close(stopped)
				tick := time.NewTicker(15 * time.Second)
				defer tick.Stop()
				for {
					select {
					case <-watch.Done():
						return
					case <-tick.C:
						if cause := q.WakeDateInventory(watch, intake.PlanPendingInventory); cause != nil && watch.Err() == nil {
							fmt.Fprintln(os.Stderr, "Date inventory dispatch failed")
						}
					}
				}
			}()
		}
		err = q.RunWithConcurrency(ctx, queueConcurrency, func(ctx context.Context, phase string, batch jobqueue.ContentIndexBatch, checkpoint func(any) error) (any, error) {
			if ordered && (phase == "scan" || phase == "coverage" || phase == "date-refresh") {
				fmt.Fprintf(os.Stderr, "Ordered inventory started; images first; capture time descending; concurrency=%d read_concurrency=%d\n", concurrency, readConcurrency)
				// 每个协程独占 SSH 客户端；读取信号量仍是所有协程共享的四路上限。
				factory := func(ctx context.Context) (ports.ContentIndexFiles, func()) {
					if remoteEnabled {
						computer := contentremote.NewComputer(ctx, remote)
						return storage.NewRemoteInventoryFiles(files, computer, reads), computer.Close
					}
					return files, func() {}
				}
				if phase == "date-refresh" {
					if intake == nil || batch.Seal || batch.Sample {
						return nil, errors.New("Invalid date refresh")
					}
					summary, cause := application.RunPendingContentInventory(ctx, intake, concurrency, factory, checkpoint)
					if cause == nil && summary.Changed > 0 {
						return summary, errors.New("Date refresh source changed")
					}
					fmt.Fprintf(os.Stderr, "Date refresh verified=%d failed=%d changed=%d\n", summary.Verified, summary.Failed, summary.Changed)
					return summary, cause
				}
				// 已知仍有未解决项时，先保留封存失败，不为必然失败的完整覆盖重读全部照片。
				if phase == "coverage" && batch.Seal && !batch.Sample && os.Getenv("IMMICH_FORK_CONTENT_INVENTORY_RESUME_VERIFIED") == "true" {
					pending, cause := catalog.InventoryPendingCount(ctx)
					if cause != nil {
						return nil, cause
					}
					if pending > 0 {
						return nil, errors.New("Inventory has unresolved assets; full coverage deferred")
					}
				}
				var summary application.ContentInventorySummary
				var err error
				if resumeVerifiedInventory(os.Getenv("IMMICH_FORK_CONTENT_INVENTORY_RESUME_VERIFIED") == "true", batch) {
					fmt.Fprintln(os.Stderr, "Resuming unresolved inventory; verified records retained; sealing disabled")
					summary, err = application.RunPendingContentInventory(ctx, catalog, concurrency, factory, checkpoint)
				} else {
					summary, err = application.RunOrderedContentInventory(ctx, catalog, concurrency, factory, checkpoint)
				}
				if err == nil && phase == "coverage" {
					pending, e := catalog.InventoryPendingCount(ctx)
					err = e
					if err == nil && pending > 0 {
						err = errors.New("Inventory has unresolved assets")
					}
				}
				return summary, err
			}
			// 每批惰性复用一个SSH会话；coverage补算也走远端，不恢复NAS本地解析。
			if remoteEnabled {
				computer := contentremote.NewComputer(ctx, remote)
				defer computer.Close()
				return application.RunContentIndexNode(ctx, catalog, storage.NewRemoteInventoryFiles(files, computer, reads), phase, batch, checkpoint)
			}
			return application.RunContentIndexNode(ctx, catalog, files, phase, batch, checkpoint)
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

// remoteInventoryParallelism 将显式raw解析为1到maximum之间的批次/读取并发，空值沿用fallback。
// fallback与maximum由调用方固定提供；返回错误时拒绝启动，不静默放大资源使用。
func remoteInventoryParallelism(raw string, fallback, maximum int) (int, error) {
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 || value > maximum {
		return 0, errors.New("Invalid remote inventory parallelism")
	}
	return value, nil
}

// verifyInventoryCoverage 检查每条未绑定资产的真实文件签名与索引；遇到失败就阻止父节点完成。
// 已验证的摘要和状态一致时不重读，状态变化或缺少独立校验值时复核逻辑原片字节。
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
		// 文件状态核验有界并行，完整读取最多同时一个，避免多份恢复缓冲区挤占内存。
		var reads = make(chan struct{}, 1)
		group, child := errgroup.WithContext(ctx)
		group.SetLimit(8)
		for _, source := range page {
			group.Go(func() error {
				var bound bool
				if e := pool.QueryRow(child, `SELECT EXISTS(SELECT 1 FROM public.fork_asset_version v JOIN public.fork_content_object o ON o.id=v."contentId" WHERE v."assetId"=$1 AND v.current AND o.state='ready' AND o."fingerprintVersion"=1)`, source.ID).Scan(&bound); e != nil || bound {
					return e
				}
				signature, e := files.InventorySignature(child, source)
				if e != nil {
					return errors.New("Inventory source changed")
				}
				valid, e := catalog.ContentIndexSignature(child, source, signature)
				if e != nil || valid {
					return e
				}
				select {
				case reads <- struct{}{}:
					defer func() { <-reads }()
				case <-child.Done():
					return child.Err()
				}
				record, e := files.InspectInventory(child, source)
				if e != nil {
					return e
				}
				if record.Failure != "" {
					return errors.New("Inventory source unavailable")
				}
				valid, e = catalog.InventoryBytesMatch(child, record)
				if e != nil {
					return e
				}
				if !valid {
					return errors.New("Inventory bytes changed")
				}
				return nil
			})
		}
		if err = group.Wait(); err != nil {
			return err
		}
		count += len(page)
		after = page[len(page)-1].ID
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

// resumeVerifiedInventory 只允许未封存、非样本运行复用持久进度，完整封存仍严格全扫。
func resumeVerifiedInventory(enabled bool, batch jobqueue.ContentIndexBatch) bool {
	return enabled && !batch.Sample && !batch.Seal
}
