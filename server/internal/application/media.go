package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"io"
	"log/slog"
	"path/filepath"
	"time"
)

// Media 组合流式文件、上传事务及原 worker 的元数据任务；不运行 TypeScript API。
type Media struct {
	content   ports.ContentUploadGate
	events    ports.MediaEvents
	workflows ports.WorkflowEvents
	store     ports.MediaStore
	files     ports.UploadFiles
	jobs      ports.MetadataJobs
}

// UseContentGate 为明确启用的新上传接入同步内容门禁；读取能力独立保留，不能随写入开关关闭。
func (s *Media) UseContentGate(gate ports.ContentUploadGate) { s.content = gate }

// NewMedia 为store/files/jobs/workflows/events构造媒体用例，不创建文件、不发起后台请求。
// workflows接收真实新建事件；events只通知关联前隐藏及分享相簿刷新。
func NewMedia(store ports.MediaStore, files ports.UploadFiles, jobs ports.MetadataJobs, workflows ports.WorkflowEvents, events ports.MediaEvents) *Media {
	return &Media{store: store, files: files, jobs: jobs, workflows: workflows, events: events}
}

// Duplicate 在 ctx 下按 actor 的普通上传内容 hash 判重，无对象返回 nil，不扩大到其他账号。
func (s *Media) Duplicate(ctx context.Context, actor domain.Actor, hash []byte) (*domain.MediaResult, error) {
	id, e := s.store.UploadDuplicate(ctx, actor.User.ID, hash)
	if errors.Is(e, ports.ErrNotFound) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	return &domain.MediaResult{ID: id, Status: "duplicate"}, nil
}

// Stage 在 ctx 下为 actor 接收 reader，name 是原始文件名，sidecar 只接受 xmp；不把文件名当磁盘路径。
func (s *Media) Stage(ctx context.Context, actor domain.Actor, name string, sidecar bool, reader io.Reader) (domain.StagedMedia, error) {
	extension := filepath.Ext(name)
	typeName := domain.MediaType(extension)
	if sidecar {
		if extension != ".xmp" && extension != ".XMP" {
			return domain.StagedMedia{}, fault(domain.Invalid, "Unsupported file type "+name)
		}
		typeName = "SIDECAR"
		extension = ".xmp"
	}
	if typeName == "" {
		return domain.StagedMedia{}, fault(domain.Invalid, "Unsupported file type "+name)
	}
	return s.files.Stage(ctx, actor.User.ID, name, extension, typeName, reader)
}

// Discard 回收本请求 file；使用独立短超时，避免已取消的 HTTP ctx 使暂存文件无法清理。
func (s *Media) Discard(file domain.StagedMedia) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.files.Discard(ctx, file)
}

// Upload 在 ctx 下提交 actor 的 input，返回结果和文件是否已持久引用；调用方只能回收未引用文件。
// 队列失败保留资产及文件并标记阶段失败，错误仍返回客户端，不能伪造元数据完成。
func (s *Media) Upload(ctx context.Context, actor domain.Actor, input domain.MediaCreate) (domain.MediaResult, bool, error) {
	for _, item := range input.Metadata {
		if reservedAssetMetadata(item.Key) {
			return domain.MediaResult{}, false, reservedMetadataError(item.Key)
		}
	}
	if err := s.CheckUploadAccess(ctx, actor, input.File.Name); err != nil {
		return domain.MediaResult{}, false, err
	}
	useContent := s.content != nil
	if selection, ok := s.content.(ports.ContentUploadSelection); ok {
		var err error
		useContent, err = selection.ReadyFor(ctx, input.File)
		if err != nil {
			return domain.MediaResult{}, false, err
		}
	} else if readiness, ok := s.content.(ports.ContentUploadReadiness); ok {
		var err error
		useContent, err = readiness.Ready(ctx)
		if err != nil {
			return domain.MediaResult{}, false, err
		}
	}
	// 首次核验前只在管理员明确选择延迟启用时保留原备份目标；就绪后自动走同步内容门禁。
	if useContent {
		return s.uploadOrdinary(ctx, actor, input)
	}
	if actor.SharedLink == nil {
		target, err := s.store.BackupUploadTarget(ctx, actor.User.ID)
		if err != nil {
			return domain.MediaResult{}, false, err
		}
		if target != nil {
			resolved, err := s.files.ResolveBackupTarget(ctx, *target)
			if err != nil {
				return domain.MediaResult{}, false, err
			}
			var result domain.MediaResult
			err = s.store.WithBackupUploadLock(ctx, func() error {
				var cause error
				result, cause = s.uploadBackup(ctx, actor, input, resolved)
				return cause
			})
			return result, false, err
		}
	}
	return s.uploadOrdinary(ctx, actor, input)
}

// uploadOrdinary 只走原普通/分享上传事务，input为本次暂存数据；返回bool说明暂存文件是否已被资产引用。
func (s *Media) uploadOrdinary(ctx context.Context, actor domain.Actor, input domain.MediaCreate) (domain.MediaResult, bool, error) {
	// 直接上传没有客户端预检。用接收流的实际摘要先处理本人重复，避免配额及动态资源副作用。
	// 并发未命中仍由 CreateMedia 的唯一约束及下方冲突分支收敛。
	if input.File.Evidence != nil {
		existing, err := s.Duplicate(ctx, actor, input.File.Hash)
		if err != nil {
			return domain.MediaResult{}, false, err
		}
		if existing != nil {
			return *existing, false, s.attachSharedUpload(ctx, actor, existing.ID)
		}
	}
	if actor.User.QuotaSize != nil && *actor.User.QuotaSize < actor.User.QuotaUsage+input.File.Size {
		return domain.MediaResult{}, false, fault(domain.Invalid, "Quota has been exceeded!")
	}
	if input.MotionID != nil {
		if err := s.beforeUploadMotion(ctx, actor, *input.MotionID); err != nil {
			return domain.MediaResult{}, false, err
		}
	}
	if e := s.files.SetTimes(ctx, input.File, input.ModifiedAt); e != nil {
		return domain.MediaResult{}, false, e
	}
	if input.Sidecar != nil {
		if e := s.files.SetTimes(ctx, *input.Sidecar, input.ModifiedAt); e != nil {
			return domain.MediaResult{}, false, e
		}
	}
	if s.content != nil {
		binding, release, err := s.content.Prepare(ctx, input.File)
		if err != nil {
			return domain.MediaResult{}, false, err
		}
		defer release()
		input.Content = binding
	}
	input.PersonalUpload = actor.SharedLink == nil
	id, e := s.store.CreateMedia(ctx, actor.User.ID, input)
	if errors.Is(e, ports.ErrMediaDuplicate) {
		result, e := s.Duplicate(ctx, actor, input.File.Hash)
		if e != nil {
			return domain.MediaResult{}, false, e
		}
		if result == nil {
			return domain.MediaResult{}, false, errors.New("duplicate upload not found")
		}
		if e = s.attachSharedUpload(ctx, actor, result.ID); e != nil {
			return domain.MediaResult{}, false, e
		}
		return *result, false, nil
	}
	if e != nil {
		return domain.MediaResult{}, false, e
	}
	// 内容版本已经与资产原子提交，上传暂存文件可在响应或失败时回收；后续任务读取版本引用。
	retained := true
	if input.Content != nil {
		if input.Content.Reused {
			slog.Info("upload_deduplicated", "kind", "physical", "files", 1, "bytes", input.File.Size)
		}
		if err := s.content.Complete(ctx, *input.Content); err != nil {
			return domain.MediaResult{}, true, err
		}
		if err := s.Discard(input.File); err != nil {
			return domain.MediaResult{}, true, err
		}
	}
	if _, e = s.jobs.ExtractMetadata(ctx, id, input.File.Type); e != nil {
		recovery, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.store.FailMediaDispatch(recovery, id)
		return domain.MediaResult{}, retained, e
	}
	if e = s.attachSharedUpload(ctx, actor, id); e != nil {
		return domain.MediaResult{}, retained, e
	}
	// 与源 AssetCreate 一样发生在元数据入队之后；重复上传不产生新建事件，失败保留已持久化的资产引用。
	if e = s.workflows.Trigger(ctx, actor.User.ID, id, "AssetCreate"); e != nil {
		return domain.MediaResult{}, retained, e
	}
	return domain.MediaResult{ID: id, Status: "created"}, retained, nil
}

// CheckUploadAccess 在ctx下保留原iPhone准备/照片模式门禁；filename为空时仅检查全部上传暂停。
// 分享绕过该门禁，非配置库所有者仍使用普通上传；拒绝返回原可重试503，不伪造接收成功。
func (s *Media) CheckUploadAccess(ctx context.Context, actor domain.Actor, filename string) error {
	if actor.SharedLink != nil {
		return nil
	}
	gate, err := s.store.BackupUploadGate(ctx, actor.User.ID)
	if err != nil {
		return err
	}
	if !gate.Owner {
		return nil
	}
	if gate.UploadsPaused {
		return fault(domain.Unavailable, "Photo backup is being prepared; retry later")
	}
	if gate.VideosPaused && filename != "" && domain.MediaType(filepath.Ext(filename)) == "VIDEO" {
		return fault(domain.Unavailable, "Video backup is paused; photos only for now")
	}
	return nil
}

// attachSharedUpload 在ctx下把id加入actor的上传分享，保留元数据入队后、AssetCreate前的原顺序。
// 相簿重复关联仍发刷新；预检头判重不经过此路径，与原拦截器一致。
func (s *Media) attachSharedUpload(ctx context.Context, actor domain.Actor, id string) error {
	if actor.SharedLink == nil {
		return nil
	}
	members, err := s.store.AttachSharedUpload(ctx, *actor.SharedLink, id)
	if err != nil {
		return err
	}
	if actor.SharedLink.AlbumID != nil && members != nil {
		return s.events.AlbumChanged(ctx, *actor.SharedLink.AlbumID, members)
	}
	return nil
}

// beforeUploadMotion 在ctx下确认actor拥有id视频并按原顺序隐藏timeline视频、发送AssetHide。
// 分享只允许自己拥有且链接可见的未锁定视频；API Key沿用上传入口scope，不额外发明asset.update要求。
// 此副作用发生在新资产创建前，重复内容在接收后判重时也保留原隐藏结果。
func (s *Media) beforeUploadMotion(ctx context.Context, actor domain.Actor, id string) error {
	elevated := actor.SharedLink == nil && actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
	allowed, err := s.store.MutableAssetIDs(ctx, actor.User.ID, []string{id}, elevated)
	if err != nil {
		return err
	}
	canLink := stringSet(allowed)[id]
	if actor.SharedLink != nil {
		shared, err := s.store.SharedAssetAccess(ctx, actor.SharedLink.ID, []string{id})
		if err != nil {
			return err
		}
		canLink = canLink && stringSet(shared)[id]
	}
	if !canLink {
		message := "Not found or no asset.update access"
		if actor.SharedLink != nil {
			message = "Not found or no asset.update permission"
		}
		return fault(domain.Invalid, message)
	}
	motion, err := s.store.MutationState(ctx, id)
	if errors.Is(err, ports.ErrNotFound) {
		return fault(domain.Invalid, "Live photo video not found")
	}
	if err != nil {
		return err
	}
	if motion.Type != "VIDEO" {
		return fault(domain.Invalid, "Live photo video must be a video")
	}
	if motion.Visibility == "timeline" {
		hidden := "hidden"
		if _, err = s.store.PatchAssetFields(ctx, actor.User.ID, []string{id}, domain.AssetFieldsPatch{Visibility: &hidden}); err != nil {
			return err
		}
		return s.events.AssetHidden(ctx, actor.User.ID, id)
	}
	return nil
}
