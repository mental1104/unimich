package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"path/filepath"
	"sync"
	"time"
)

// photoEditCommit 保存同一API进程对一个版本的单次提交结果，关闭done后所有等待者共享同一行/错误。
type photoEditCommit struct {
	done chan struct{}
	row  domain.PhotoEditVersion
	err  error
}

// PhotoEditCommitter 编排原固定ID导入与追加叠放；已开始提交不随HTTP断开取消，API关闭时终止并等待。
type PhotoEditCommitter struct {
	ctx     context.Context
	cancel  context.CancelFunc
	service *PhotoEdit
	media   *Media
	update  *AssetUpdate
	store   ports.PhotoEditCommitStore
	reader  ports.MediaReader
	cleanup ports.AssetFileJobs
	events  ports.PhotoEditCommitEvents
	tasks   ports.PhotoEditRecoveryTasks
	mu      sync.Mutex
	active  map[string]*photoEditCommit
	closing bool
	wg      sync.WaitGroup
}

// NewPhotoEditCommitter 借用service的权限/工作台、media的上传/队列及store等原生端口。
// parent仅控制API生命周期；返回值必须在关闭底层连接前Close，不创建目录或启动任务。
func NewPhotoEditCommitter(parent context.Context, service *PhotoEdit, media *Media, update *AssetUpdate, store ports.PhotoEditCommitStore, reader ports.MediaReader, cleanup ports.AssetFileJobs, events ports.PhotoEditCommitEvents, tasks ports.PhotoEditRecoveryTasks) *PhotoEditCommitter {
	ctx, cancel := context.WithCancel(parent)
	return &PhotoEditCommitter{ctx: ctx, cancel: cancel, service: service, media: media, update: update, store: store, reader: reader, cleanup: cleanup, events: events, tasks: tasks, active: map[string]*photoEditCommit{}}
}

// Close 禁止新增提交，取消本API拥有的后台提交并等待退出；不删除已发布的hidden资产或已有工作台结果。
func (c *PhotoEditCommitter) Close() {
	c.mu.Lock()
	c.closing = true
	c.cancel()
	c.mu.Unlock()
	c.wg.Wait()
}

// Commit 在ctx下重新检查actor/assetID/id；导入开始后借用API生命周期，断开请求仅停止本等待者。
// 本人手工版本可在pending/failed状态入栈，已提交版本直接复用；同版本并发只运行一次publish。
func (c *PhotoEditCommitter) Commit(ctx context.Context, actor domain.Actor, assetID, id string) (domain.PhotoEditVersion, error) {
	source, e := c.service.source(ctx, actor, assetID)
	if e != nil {
		return domain.PhotoEditVersion{}, e
	}
	if e = c.update.requireMutable(ctx, actor, []string{assetID}); e != nil {
		return domain.PhotoEditVersion{}, e
	}
	row, e := c.service.version(ctx, actor, assetID, id)
	if e != nil {
		return row, e
	}
	if row.Kind != "upload" {
		return row, fault(domain.Invalid, "Only manually uploaded photos can enter the stack")
	}
	if row.CommittedAt != nil {
		return row, nil
	}
	c.mu.Lock()
	if c.closing {
		c.mu.Unlock()
		return row, context.Canceled
	}
	task := c.active[row.ID]
	if task == nil {
		task = &photoEditCommit{done: make(chan struct{})}
		c.active[row.ID] = task
		c.wg.Add(1)
		// 结果在关闭done之前发布；active与关闭门禁共用一把锁，保证Close开始后不再Add。
		go func() {
			defer c.wg.Done()
			result, failure := c.publish(c.ctx, actor, row, source.FileCreatedAt)
			c.mu.Lock()
			task.row, task.err = result, failure
			delete(c.active, row.ID)
			close(task.done)
			c.mu.Unlock()
		}()
	}
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return row, ctx.Err()
	case <-task.done:
		return task.row, task.err
	}
}

// publish 为actor/row执行固定ID导入、原叠放事务及提交时间写回；capturedAt只作为原片拍摄时间回退。
func (c *PhotoEditCommitter) publish(ctx context.Context, actor domain.Actor, row domain.PhotoEditVersion, capturedAt time.Time) (domain.PhotoEditVersion, error) {
	if e := c.importMedia(ctx, actor, row, capturedAt); e != nil {
		return row, e
	}
	_, changed, e := c.store.AppendPhotoEditStack(ctx, actor.User.ID, row.AssetID, row.ID)
	if e != nil {
		return row, e
	}
	if changed {
		if e = c.events.PhotoEditStackChanged(ctx, actor.User.ID); e != nil {
			return row, e
		}
	}
	return c.service.versions.CommitPhotoEditVersion(ctx, row.ID, time.Now().Truncate(time.Millisecond))
}

// importMedia 先按版本ID恢复既有资产，否则复制独立工作台字节并走原上传权限/配额/元数据/事件顺序。
// 新资产先hidden；原片、已有叠放和工作台文件始终保留，后续失败可用同一ID重试。
func (c *PhotoEditCommitter) importMedia(ctx context.Context, actor domain.Actor, row domain.PhotoEditVersion, capturedAt time.Time) error {
	existing, e := c.service.assets.AssetDetail(ctx, row.ID, actor.User.ID, false)
	if e == nil {
		if existing.OwnerID != actor.User.ID || existing.DeletedAt != nil {
			return fault(domain.Invalid, "The reserved photo asset is unavailable")
		}
		if existing.Visibility == "hidden" {
			stream, info, e := c.reader.OpenMedia(ctx, existing.OriginalPath)
			if e != nil {
				return e
			}
			_ = stream.Close()
			if existing.EXIF == nil {
				if e = c.store.EnsurePhotoEditExif(ctx, row.ID, info.Size); e != nil {
					return e
				}
			}
			if e = c.tasks.QueueAssetTasks(ctx, []string{row.ID}, "metadata-extraction", false); e != nil {
				return e
			}
			if _, e = c.media.jobs.ExtractMetadata(ctx, row.ID, existing.Type); e != nil {
				return e
			}
		}
		return nil
	}
	if !errors.Is(e, ports.ErrNotFound) {
		return e
	}
	source, _, e := c.service.files.File(ctx, row.OwnerID, row.ID, "image."+row.Extension)
	if e != nil {
		return e
	}
	file, e := c.media.files.Stage(ctx, actor.User.ID, row.Filename, filepath.Ext(row.Filename), "IMAGE", source)
	_ = source.Close()
	if e != nil {
		return e
	}
	// 原storeUpload在复制之后检查配额，失败通过原FileDelete队列回收本次唯一副本。
	created := false
	run := func() error {
		if actor.User.QuotaSize != nil && *actor.User.QuotaSize < actor.User.QuotaUsage+file.Size {
			return fault(domain.Invalid, "Quota has been exceeded!")
		}
		modified := time.Now().Truncate(time.Millisecond)
		if e = c.media.files.SetTimes(ctx, file, modified); e != nil {
			return e
		}
		input := domain.MediaCreate{File: file, CreatedAt: capturedAt, ModifiedAt: modified, Visibility: "hidden"}
		if c.media.content != nil {
			binding, release, cause := c.media.content.Prepare(ctx, file)
			if cause != nil {
				return cause
			}
			defer release()
			input.Content = binding
		}
		if e = c.store.CreatePhotoEditMedia(ctx, actor.User.ID, row.ID, input); e != nil {
			return e
		}
		created = true
		if input.Content != nil {
			if e = c.media.content.Complete(ctx, *input.Content); e != nil {
				return e
			}
			if e = c.media.Discard(file); e != nil {
				return e
			}
		}
		if _, e = c.media.jobs.ExtractMetadata(ctx, row.ID, "IMAGE"); e != nil {
			return e
		}
		if e = c.store.AddPhotoEditUsage(ctx, actor.User.ID, file.Size); e != nil {
			return e
		}
		return c.media.workflows.Trigger(ctx, actor.User.ID, row.ID, "AssetCreate")
	}
	if e = run(); e == nil {
		return nil
	}
	// 与原错误顺序一致：先交接新路径清理，再处理唯一冲突或删除本次精确资产行；清理失败仍向调用方传播。
	if cleanupError := c.cleanup.DeleteAssetFiles(ctx, []string{file.Path}); cleanupError != nil {
		return cleanupError
	}
	if errors.Is(e, ports.ErrMediaDuplicate) {
		if _, lookup := c.media.store.UploadDuplicate(ctx, actor.User.ID, file.Hash); lookup != nil {
			return lookup
		}
		return fault(domain.Conflict, "An identical photo already exists in Immich")
	}
	if created {
		if rollbackError := c.store.RollbackPhotoEditMedia(ctx, actor.User.ID, row.ID, file.Path); rollbackError != nil {
			return rollbackError
		}
	}
	return e
}
