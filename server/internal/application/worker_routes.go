package application

import (
	"context"
	"errors"
	"log/slog"
	"sort"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerBodies 是完整标准角色的静态业务依赖，不提供运行时注册或缺省成功替身。
// Background和Sidecar沿既有分组实现，缩略图三个入口共享实际渲染/配置资源，由装配层负责关闭。
type WorkerBodies struct {
	Background                                                                      BackgroundWorkerHandlers
	Sidecar                                                                         SidecarWorkerHandlers
	Metadata, Raw, Video, FaceDetection, FacialRecognition, SmartSearch, Duplicates ports.WorkerJobHandler
	ThumbnailsQueue, AssetThumbnails, PersonThumbnails                              ports.WorkerJobHandler
	Template, Migration, Library, Notifications, Backup, OCR, Workflow, Integrity   ports.WorkerJobHandler
}

// WorkerJobRoute 描述原装饰器注册的任务名及队列，不包含可变处理器或连接。
type WorkerJobRoute struct{ Name, Queue string }

// workerBodyRoute 保存单个不可变绑定；其业务处理器由角色借用，执行器负责外层账本/事件。
type workerBodyRoute struct {
	queue   string
	handler ports.WorkerJobHandler
}

// WorkerBodyRouter 复用原JobRepository.run按JobName选择处理器的边界；不消费任务或持有基础设施。
type WorkerBodyRouter struct{ routes map[string]workerBodyRoute }

// NewWorkerBodyRouter 要求所有标准业务分组齐备；静态注册68个原任务，保留空search和视频元数据队列无独立任务的事实。
// 构造不连接数据库或读取配置，不把某个已迁移子集当作完整角色。
func NewWorkerBodyRouter(b WorkerBodies) (*WorkerBodyRouter, error) {
	bg := b.Background
	for _, handler := range []ports.WorkerJobHandler{bg.Maintenance, bg.PersonCleanup, bg.AuditCleanup, bg.Trash, bg.AssetDelete, bg.FileDelete, bg.UserDeleteCheck, bg.UserDelete, bg.HLSCleanup, bg.MemoryGenerate, bg.VersionCheck, b.Sidecar.Selection, b.Sidecar.Write, b.Metadata, b.Raw, b.Video, b.FaceDetection, b.FacialRecognition, b.SmartSearch, b.Duplicates, b.ThumbnailsQueue, b.AssetThumbnails, b.PersonThumbnails, b.Template, b.Migration, b.Library, b.Notifications, b.Backup, b.OCR, b.Workflow, b.Integrity} {
		if handler == nil {
			return nil, errors.New("all standard worker business handlers required")
		}
	}
	s := &WorkerBodyRouter{routes: map[string]workerBodyRoute{}}
	// add只用于下面固定清单；重复名称使构造失败，不能由后注册者覆盖已验证行为。
	add := func(queue string, handler ports.WorkerJobHandler, names ...string) error {
		for _, name := range names {
			if _, exists := s.routes[name]; exists {
				return errors.New("duplicate standard worker job")
			}
			s.routes[name] = workerBodyRoute{queue, handler}
		}
		return nil
	}
	groups := []struct {
		queue   string
		handler ports.WorkerJobHandler
		names   []string
	}{
		{"backgroundTask", backgroundWorkerHandler{bg}, []string{"AssetDelete", "AssetDeleteCheck", "AssetEmptyTrash", "AuditTableCleanup", "AuthChallengeCleanup", "FileDelete", "HlsSessionCleanup", "MemoryCleanup", "MemoryGenerate", "NotificationsCleanup", "PersonCleanup", "SessionCleanup", "TagCleanup", "UserDelete", "UserDeleteCheck", "UserSyncUsage", "VersionCheck"}},
		{"sidecar", sidecarWorkerHandler{b.Sidecar}, []string{"SidecarCheck", "SidecarQueueAll", "SidecarWrite"}},
		{"metadataExtraction", b.Metadata, []string{"AssetExtractMetadata", "AssetExtractMetadataQueueAll"}},
		{"nikonPairing", b.Raw, []string{"AssetStackNikonPair"}},
		{"thumbnailGeneration", b.ThumbnailsQueue, []string{"AssetGenerateThumbnailsQueueAll"}},
		{"thumbnailGeneration", b.AssetThumbnails, []string{"AssetGenerateThumbnails"}},
		{"thumbnailGeneration", b.PersonThumbnails, []string{"PersonGenerateThumbnail"}},
		{"editor", b.AssetThumbnails, []string{"AssetEditThumbnailGeneration"}},
		{"videoConversion", b.Video, []string{"AssetEncodeVideo", "AssetEncodeVideoQueueAll"}},
		{"faceDetection", b.FaceDetection, []string{"AssetDetectFaces", "AssetDetectFacesQueueAll"}},
		{"facialRecognition", b.FacialRecognition, []string{"FacialRecognition", "FacialRecognitionQueueAll"}},
		{"smartSearch", b.SmartSearch, []string{"SmartSearch", "SmartSearchQueueAll"}},
		{"duplicateDetection", b.Duplicates, []string{"AssetDetectDuplicates", "AssetDetectDuplicatesQueueAll"}},
		{"storageTemplateMigration", b.Template, []string{"StorageTemplateMigration", "StorageTemplateMigrationSingle"}},
		{"migration", b.Migration, []string{"AssetFileMigration", "FileMigrationQueueAll", "PersonFileMigration"}},
		{"library", b.Library, []string{"LibraryDelete", "LibraryDeleteCheck", "LibraryRemoveAsset", "LibraryScanAssetsQueueAll", "LibraryScanQueueAll", "LibrarySyncAssets", "LibrarySyncFiles", "LibrarySyncFilesQueueAll"}},
		{"notifications", b.Notifications, []string{"NotifyAlbumInvite", "NotifyAlbumUpdate", "NotifyUserSignup", "SendMail"}},
		{"backupDatabase", b.Backup, []string{"DatabaseBackup"}},
		{"ocr", b.OCR, []string{"Ocr", "OcrQueueAll"}},
		{"workflow", b.Workflow, []string{"WorkflowAssetTrigger"}},
		{"integrityCheck", b.Integrity, []string{"IntegrityChecksumFiles", "IntegrityChecksumFilesRefresh", "IntegrityDeleteReports", "IntegrityDeleteReportType", "IntegrityMissingFiles", "IntegrityMissingFilesQueueAll", "IntegrityMissingFilesRefresh", "IntegrityUntrackedFiles", "IntegrityUntrackedFilesQueueAll", "IntegrityUntrackedRefresh"}},
	}
	for _, group := range groups {
		if err := add(group.queue, group.handler, group.names...); err != nil {
			return nil, err
		}
	}
	if len(s.routes) != 68 {
		return nil, errors.New("incomplete standard worker routing")
	}
	return s, nil
}

// Routes 返回按任务名排序的新切片供装配核对；修改它不能改变内部处理器或队列绑定。
func (s *WorkerBodyRouter) Routes() []WorkerJobRoute {
	result := make([]WorkerJobRoute, 0, len(s.routes))
	for name, route := range s.routes {
		result = append(result, WorkerJobRoute{name, route.queue})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

// HandleWorkerJob 在ctx下按原JobName绑定路由，保留外层执行器所见的输入队列及完整负载。
// 业务层拿到注册队列以复用其边界；原JobRepository.run同样按名字调用而不按来件队列重新选处理器。
// 原默认禁用队列和未知名称返回skipped，不删除或重投已有作业；未知名称保留诊断。
func (s *WorkerBodyRouter) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	route, exists := s.routes[job.Name]
	if !exists {
		slog.Warn("Skipping unknown job", "job", job.Name)
		return domain.WorkerJobSkipped, nil
	}
	switch route.queue {
	case "videoConversion", "storageTemplateMigration", "migration":
		return domain.WorkerJobSkipped, nil
	}
	job.Queue = route.queue
	return route.handler.HandleWorkerJob(ctx, job)
}

var _ ports.WorkerJobHandler = (*WorkerBodyRouter)(nil)
