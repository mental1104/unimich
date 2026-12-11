package application

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// ContentInventoryFilesFactory 为每个工作协程创建独占文件适配器和关闭函数。
// ctx 控制远端会话生命周期，适配器不可跨协程共享；关闭函数由调度器恰好调用一次。
type ContentInventoryFilesFactory func(context.Context) (ports.ContentIndexFiles, func())

// RunOrderedContentInventory 先处理全部照片，再处理视频和其他类型；同类沿 plan 顺序领取。
// ctx 取消终止读取；store 保存前核对版本；parallelism 限制文件并发，factory 隔离 SSH 会话。
// checkpoint 串行发布真实文件完成进度并响应暂停；单文件失败保留证据继续，基础设施错误取消本次运行。
// 返回已处理摘要或错误；不封存、不删除旧 DAG、不更改已入队的范围身份。
func RunOrderedContentInventory(ctx context.Context, store ports.OrderedContentIndexStore, parallelism int, factory ContentInventoryFilesFactory, checkpoint func(any) error) (ContentInventorySummary, error) {
	var summary ContentInventorySummary
	if parallelism < 1 || parallelism > 16 {
		return summary, errors.New("Invalid ordered inventory concurrency")
	}
	plan, err := store.PlanOrderedInventory(ctx)
	if err != nil {
		return summary, err
	}
	return runOrderedInventory(ctx, store, parallelism, factory, checkpoint, plan)
}

// RunPendingContentInventory 从持久证据接续未封存运行，不重新遍历已核验照片或视频。
// 不设置目录ready；缺失/失败/变化项仍处理并保留失败，不能用于全库封存。
func RunPendingContentInventory(ctx context.Context, store ports.PendingOrderedContentIndexStore, parallelism int, factory ContentInventoryFilesFactory, checkpoint func(any) error) (ContentInventorySummary, error) {
	if parallelism < 1 || parallelism > 16 {
		return ContentInventorySummary{}, errors.New("Invalid ordered inventory concurrency")
	}
	plan, err := store.PlanPendingInventory(ctx)
	if err != nil {
		return ContentInventorySummary{}, err
	}
	return runOrderedInventory(ctx, store, parallelism, factory, checkpoint, plan)
}

func runOrderedInventory(ctx context.Context, store ports.OrderedContentIndexStore, parallelism int, factory ContentInventoryFilesFactory, checkpoint func(any) error, plan []domain.ContentInventoryOrder) (ContentInventorySummary, error) {
	var summary ContentInventorySummary
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	started := time.Now()
	var firstErr error
	// 每一类型等待所有在途文件退出，不能在旧照片尚未结束时领取视频。
	for _, mediaType := range []string{"IMAGE", "VIDEO", "OTHER"} {
		jobs := make(chan domain.ContentInventoryOrder)
		var workers sync.WaitGroup
		for range parallelism {
			workers.Add(1)
			// 每个协程只借用自己的文件适配器；取消会关闭底层远端连接。
			go func() {
				defer workers.Done()
				files, closeFiles := factory(ctx)
				defer closeFiles()
				for item := range jobs {
					result, processErr := inspectOrderedSource(ctx, store, files, item.ID)
					mu.Lock()
					if processErr == nil {
						summary.Scanned += result.Scanned
						summary.Verified += result.Verified
						summary.Failed += result.Failed
						summary.Changed += result.Changed
						processErr = checkpoint(struct {
							Summary   ContentInventorySummary
							MediaType string
							ElapsedMS int64
						}{summary, mediaType, time.Since(started).Milliseconds()})
					}
					if processErr != nil && firstErr == nil {
						firstErr = processErr
						cancel()
					}
					mu.Unlock()
					if processErr != nil {
						return
					}
				}
			}()
		}
		for _, item := range plan {
			if item.Type != mediaType && !(mediaType == "OTHER" && item.Type != "IMAGE" && item.Type != "VIDEO") {
				continue
			}
			select {
			case jobs <- item:
			case <-ctx.Done():
			}
			if ctx.Err() != nil {
				break
			}
		}
		close(jobs)
		workers.Wait()
		if firstErr != nil {
			return summary, firstErr
		}
		if err := ctx.Err(); err != nil {
			return summary, err
		}
	}
	return summary, nil
}

// inspectOrderedSource 重新读取 id 的当前版本，复用真实文件签名匹配的证据；ctx 取消不提交成功。
// 返回单文件统计；解析失败正常持久化，网络/数据库错误交给外层有界重试，不能伪装成文件失败。
func inspectOrderedSource(ctx context.Context, store ports.OrderedContentIndexStore, files ports.ContentIndexFiles, id string) (ContentInventorySummary, error) {
	var result ContentInventorySummary
	source, err := store.InventorySource(ctx, id)
	if err != nil {
		return result, err
	}
	signature, statErr := files.InventorySignature(ctx, source)
	valid := false
	if statErr == nil {
		if files, ok := files.(ports.ContentIndexFilesystem); ok {
			source.Filesystem, err = files.InventoryFilesystem(ctx, source)
			if err != nil {
				return result, err
			}
		}
		valid, err = store.ContentIndexSignature(ctx, source, signature)
		if err != nil {
			return result, err
		}
	}
	if !valid {
		record, err := files.InspectInventory(ctx, source)
		if err != nil {
			return result, err
		}
		stored, err := store.RecordInventory(ctx, record)
		if err != nil {
			return result, err
		}
		if !stored {
			result.Changed++
		} else if record.Failure != "" {
			result.Failed++
		} else {
			valid = true
		}
	}
	result.Scanned = 1
	if valid {
		result.Verified = 1
	}
	return result, nil
}
