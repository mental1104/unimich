package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"time"
)

// ContentIndexAdmin 只调度和观察真实回填任务；构造时不会扫描、投递或封存。
type ContentIndexAdmin struct {
	store     ports.ContentIndexStore
	queue     ports.ContentIndexQueue
	requested bool
}

// NewContentIndexAdmin 借用 store/queue，requested 表示生产门禁配置，不代表覆盖已完成。
func NewContentIndexAdmin(store ports.ContentIndexStore, queue ports.ContentIndexQueue, requested bool) *ContentIndexAdmin {
	return &ContentIndexAdmin{store, queue, requested}
}

// Progress 在 ctx 下先读取队列再读取持久覆盖；错误不伪造零失败或就绪。
func (s *ContentIndexAdmin) Progress(ctx context.Context) (domain.ContentIndexProgress, error) {
	var out domain.ContentIndexProgress
	q, err := s.queue.Overview(ctx)
	if err != nil {
		return out, err
	}
	c, err := s.store.ContentIndexCounts(ctx)
	if err != nil {
		return out, err
	}
	return domain.ContentIndexProgress{ContentIndexCounts: c, Queue: q, GateRequested: s.requested, GateReady: s.requested && c.Sealed && c.Pending == 0}, nil
}

// Command 串行处理管理员 command；start 只在没有未完成作业时规划全库，重试要求指定原失败节点。
// 数据写入成功后若状态查询失败仍返回错误，调用者重读真实状态，不猜测回滚。
func (s *ContentIndexAdmin) Command(ctx context.Context, command, id string) (domain.ContentIndexProgress, error) {
	err := s.queue.WithControl(ctx, func(ctx context.Context) error {
		switch command {
		case "pause":
			return s.queue.Pause(ctx)
		case "resume":
			return s.queue.Resume(ctx)
		case "retry":
			if id == "" {
				return &domain.Fault{Kind: domain.Invalid, Message: "Failed job ID required"}
			}
			if err := s.queue.Retry(ctx, id); err != nil {
				return err
			}
			return s.queue.Resume(ctx)
		case "start":
			state, err := s.queue.Overview(ctx)
			if err != nil {
				return err
			}
			if state.Counts["active"]+state.Counts["waiting"]+state.Counts["paused"]+state.Counts["waiting-children"]+state.Counts["delayed"] > 0 {
				return &domain.Fault{Kind: domain.Conflict, Message: "Inventory run already exists; resume or retry it"}
			}
			ranges, err := s.store.PlanContentIndex(ctx)
			if err != nil {
				return err
			}
			if err = s.queue.Start(ctx, ranges); err != nil {
				return err
			}
			return s.queue.Resume(ctx)
		default:
			return &domain.Fault{Kind: domain.Invalid, Message: "Invalid inventory command"}
		}
	})
	if err != nil {
		return domain.ContentIndexProgress{}, err
	}
	return s.Progress(ctx)
}

// RunContentIndexNode 执行一个固定范围或依赖父节点；checkpoint 每个文件提交后持久化并处理暂停。
// 失败重放当前批次，已验证且文件签名未变的索引可复用；错误文件保留失败状态，不让父节点开门。
func RunContentIndexNode(ctx context.Context, store ports.ContentIndexStore, files ports.ContentIndexFiles, phase string, b domain.ContentIndexRange, checkpoint func(any) error) (any, error) {
	var summary ContentInventorySummary
	started := time.Now()
	if phase == "finish" {
		if !b.Sample && b.Seal {
			if err := store.SealInventory(ctx); err != nil {
				return nil, err
			}
		}
		return struct{ Verified, Sealed bool }{true, !b.Sample && b.Seal}, nil
	}
	if phase != "scan" && phase != "coverage" {
		return nil, errors.New("Unknown inventory phase")
	}
	if phase == "coverage" && b.Sample {
		return summary, nil
	}
	after := b.After
	if phase == "coverage" {
		after = "00000000-0000-0000-0000-000000000000"
	}
	if phase == "scan" && (after == "" || b.Through <= after) {
		return nil, errors.New("Invalid inventory range")
	}
	for {
		page, err := store.InventorySources(ctx, after, 100)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for _, source := range page {
			if phase == "scan" && source.ID > b.Through {
				break
			}
			if source.ID <= after {
				return nil, errors.New("Inventory cursor did not advance")
			}
			signature, statErr := files.InventorySignature(ctx, source)
			valid := false
			if statErr == nil {
				if files, ok := files.(ports.ContentIndexFilesystem); ok {
					source.Filesystem, err = files.InventoryFilesystem(ctx, source)
					if err != nil {
						return nil, err
					}
				}
				valid, err = store.ContentIndexSignature(ctx, source, signature)
				if err != nil {
					return nil, err
				}
			}
			// 覆盖节点同时补齐计划后新增或被旧上传更新的源，避免维持上传期间出现永久无法封存的缺口。
			if !valid {
				record, e := files.InspectInventory(ctx, source)
				if e != nil {
					return nil, e
				}
				stored, e := store.RecordInventory(ctx, record)
				if e != nil {
					return nil, e
				}
				if !stored {
					summary.Changed++
				} else if record.Failure != "" {
					summary.Failed++
				} else {
					valid = true
				}
			}
			summary.Scanned++
			if valid {
				summary.Verified++
			}
			after = source.ID
			if err = checkpoint(struct {
				Summary   ContentInventorySummary
				ElapsedMS int64
			}{summary, time.Since(started).Milliseconds()}); err != nil {
				return nil, err
			}
		}
		if phase == "scan" && page[len(page)-1].ID >= b.Through {
			break
		}
	}
	if summary.Failed+summary.Changed > 0 {
		return summary, errors.New("Inventory batch has unresolved files")
	}
	if phase == "coverage" {
		pending, err := store.InventoryPendingCount(ctx)
		if err != nil {
			return nil, err
		}
		if pending > 0 {
			return nil, errors.New("Inventory has unresolved assets")
		}
	}
	return summary, nil
}
