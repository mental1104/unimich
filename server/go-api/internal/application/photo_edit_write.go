package application

import (
	"context"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// photoEditTask 保存提交时已授权的身份和版本；后台执行仍重新核对原片权限。
type photoEditTask struct {
	actor domain.Actor
	row   domain.PhotoEditVersion
}

// PhotoEditWriter 拥有单API的串行分析队列；mu保护队列、进度和关闭门禁，notify只作唤醒信号。
// HTTP取消只终止接收过程，入队任务归API生命周期；Close禁止新增并取消/等待自有worker。
type PhotoEditWriter struct {
	ctx       context.Context
	cancel    context.CancelFunc
	service   *PhotoEdit
	workspace ports.PhotoEditWorkspace
	libraries ports.LibraryStore
	mediaRoot string
	analysis  ports.PhotoEditAnalysis
	mu        sync.Mutex
	closing   bool
	queue     []photoEditTask
	active    map[string]domain.PhotoEditProgress
	notify    chan struct{}
	done      chan struct{}
}

// NewPhotoEditWriter 借用service/workspace/libraries/analysis，mediaRoot为原StorageCore媒体根。
// parent仅控制API寿命；返回值必须先于模型、文件、数据库关闭，不能在请求作用域创建。
func NewPhotoEditWriter(parent context.Context, service *PhotoEdit, workspace ports.PhotoEditWorkspace, libraries ports.LibraryStore, mediaRoot string, analysis ports.PhotoEditAnalysis) *PhotoEditWriter {
	ctx, cancel := context.WithCancel(parent)
	writer := &PhotoEditWriter{ctx: ctx, cancel: cancel, service: service, workspace: workspace, libraries: libraries, mediaRoot: mediaRoot, analysis: analysis, active: map[string]domain.PhotoEditProgress{}, notify: make(chan struct{}, 1), done: make(chan struct{})}
	service.progress = writer.snapshot
	go writer.work()
	return writer
}

// snapshot 返回id进度的独立副本；调用者不持锁，不得修改共享任务状态。
func (w *PhotoEditWriter) snapshot(id string) *domain.PhotoEditProgress {
	w.mu.Lock()
	defer w.mu.Unlock()
	value, ok := w.active[id]
	if !ok {
		return nil
	}
	return &value
}

// Close 取消并等待自有串行任务；不删除上传或报告，已退出任务的数据库错误不会被伪造为ready。
func (w *PhotoEditWriter) Close() { w.mu.Lock(); w.closing = true; w.cancel(); w.mu.Unlock(); <-w.done }

// validateRoot 在ctx下汇总所有非删除外部库保护路径；不能只检查当前用户的库。
func (w *PhotoEditWriter) validateRoot(ctx context.Context) error {
	// 原实现先拒绝未配置根，避免数据库故障改变这一错误边界。
	if !path.IsAbs(w.service.root) {
		return fault(domain.Unavailable, "Configure an absolute IMMICH_PHOTO_EDIT_DIR")
	}
	if e := w.workspace.ValidateRoot(ctx, nil); e != nil {
		return e
	}
	libraries, e := w.libraries.Libraries(ctx)
	if e != nil {
		return e
	}
	protected := []string{w.mediaRoot}
	for _, library := range libraries {
		protected = append(protected, library.ImportPaths...)
	}
	return w.workspace.ValidateRoot(ctx, protected)
}

// Generate 在ctx下先检查分析开关、独立目录和本人原片，再建pending版本并入串行队列。
func (w *PhotoEditWriter) Generate(ctx context.Context, actor domain.Actor, assetID, direction string) (domain.PhotoEditVersion, error) {
	if !w.service.analysisEnabled {
		return domain.PhotoEditVersion{}, fault(domain.Unavailable, "Photo Copilot analysis is disabled")
	}
	if e := w.validateRoot(ctx); e != nil {
		return domain.PhotoEditVersion{}, e
	}
	source, e := w.service.source(ctx, actor, assetID)
	if e != nil {
		return domain.PhotoEditVersion{}, e
	}
	row, e := w.service.versions.CreatePhotoEditVersion(ctx, domain.PhotoEditVersion{ID: domain.NewFutoUUID(), OwnerID: actor.User.ID, AssetID: assetID, AssetName: source.OriginalName, Kind: "codex", Filename: "codex-preview.jpg", Extension: "jpg", Note: direction})
	if e != nil {
		return row, e
	}
	if e = w.enqueue(actor, row); e != nil {
		return row, e
	}
	return w.service.withProgress(row), nil
}

var photoEditReserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\..*)?$`)

// photoEditFilename 保留原POSIX basename和sanitize-filename过滤顺序；实际extension来自解码器。
// 文件显示名从不参与磁盘路径；UTF-8先限255字节，再按JS UTF-16上限180截断。
func photoEditFilename(original, extension string) string {
	base := path.Base(strings.ReplaceAll(original, "\\", "/"))
	dot := strings.LastIndexByte(base, '.')
	if dot > 0 {
		base = base[:dot]
	}
	base = strings.Map(func(r rune) rune {
		if r < 32 || (r >= 127 && r <= 159) || strings.ContainsRune(`/?:<>\:*|"`, r) {
			return -1
		}
		return r
	}, base)
	if strings.Trim(base, ".") == "" || photoEditReserved.MatchString(base) {
		base = ""
	}
	base = strings.TrimRight(base, ". ")
	if len(base) > 255 {
		base = base[:255]
		for !utf8.ValidString(base) {
			base = base[:len(base)-1]
		}
	}
	units := utf16.Encode([]rune(base))
	if len(units) > 180 {
		base = string(utf16.Decode(units[:180]))
	}
	if base == "" {
		base = "edited"
	}
	return base + "." + extension
}

// Upload 在ctx下先校验父版和真实内容，保存原字节/预览后创建版本；分析关闭时仍允许保留手工版本。
// editor/parentID/note由HTTP DTO校验；输入只允许本次32MiB以内文件，原片不参与写入。
func (w *PhotoEditWriter) Upload(ctx context.Context, actor domain.Actor, assetID string, parentID *string, editor, note, filename string, input []byte) (domain.PhotoEditVersion, error) {
	if e := w.validateRoot(ctx); e != nil {
		return domain.PhotoEditVersion{}, e
	}
	source, e := w.service.source(ctx, actor, assetID)
	if e != nil {
		return domain.PhotoEditVersion{}, e
	}
	if parentID != nil && *parentID != "" {
		if _, e = w.service.version(ctx, actor, assetID, *parentID); e != nil {
			return domain.PhotoEditVersion{}, e
		}
	}
	if len(input) == 0 {
		return domain.PhotoEditVersion{}, fault(domain.Invalid, "An edited image file is required")
	}
	info, e := w.workspace.InspectImage(ctx, input)
	extension := map[string]string{"jpeg": "jpg", "png": "png", "webp": "webp", "tiff": "tiff", "heif": "heic"}[info.Format]
	if e != nil || !info.UploadAccepted || extension == "" {
		return domain.PhotoEditVersion{}, fault(domain.Invalid, "Upload a single JPEG, PNG, WebP, TIFF, or HEIC image")
	}
	id := domain.NewFutoUUID()
	if e = w.workspace.SaveUpload(ctx, actor.User.ID, id, extension, input); e != nil {
		return domain.PhotoEditVersion{}, fault(domain.Invalid, "The uploaded image could not be decoded or saved")
	}
	row, e := w.service.versions.CreatePhotoEditVersion(ctx, domain.PhotoEditVersion{ID: id, OwnerID: actor.User.ID, AssetID: assetID, AssetName: source.OriginalName, ParentID: parentID, Kind: "upload", Editor: &editor, Filename: photoEditFilename(filename, extension), Extension: extension, Note: note})
	if e != nil {
		return row, e
	}
	if w.service.analysisEnabled {
		if e = w.enqueue(actor, row); e != nil {
			return row, e
		}
	}
	return w.service.withProgress(row), nil
}

// Retry 在ctx下保留ready/正在处理版本；仅失败或闲置pending版重新置pending并入队，旧报告不删除。
func (w *PhotoEditWriter) Retry(ctx context.Context, actor domain.Actor, assetID, id string) (domain.PhotoEditVersion, error) {
	if !w.service.analysisEnabled {
		return domain.PhotoEditVersion{}, fault(domain.Unavailable, "Photo Copilot analysis is disabled")
	}
	if e := w.validateRoot(ctx); e != nil {
		return domain.PhotoEditVersion{}, e
	}
	if _, e := w.service.source(ctx, actor, assetID); e != nil {
		return domain.PhotoEditVersion{}, e
	}
	row, e := w.service.version(ctx, actor, assetID, id)
	if e != nil {
		return row, e
	}
	if row.State == "ready" || w.snapshot(id) != nil {
		return w.service.withProgress(row), nil
	}
	row, e = w.service.versions.SetPhotoEditVersionState(ctx, id, "pending")
	if e != nil {
		return row, e
	}
	if e = w.enqueue(actor, row); e != nil {
		return row, e
	}
	return w.service.withProgress(row), nil
}

// enqueue 在持锁状态下去重并追加；notify容量1即可，因为worker每次取任务前都会重查队列。
func (w *PhotoEditWriter) enqueue(actor domain.Actor, row domain.PhotoEditVersion) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closing || w.ctx.Err() != nil {
		return context.Canceled
	}
	if _, ok := w.active[row.ID]; ok {
		return nil
	}
	w.active[row.ID] = domain.PhotoEditProgress{Stage: "queued", QueuedAt: time.Now().UnixMilli()}
	w.queue = append(w.queue, photoEditTask{actor: actor, row: row})
	select {
	case w.notify <- struct{}{}:
	default:
	}
	return nil
}

// updateProgress 接收当前任务固定阶段和摘要增量；锁只覆盖内存快照，不覆盖模型/数据库I/O。
func (w *PhotoEditWriter) updateProgress(id, stage, delta string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	value, ok := w.active[id]
	if !ok {
		return
	}
	if stage != "" {
		value.Stage = stage
	}
	if delta != "" {
		units := utf16.Encode([]rune(value.Summary + delta))
		if len(units) > 5000 {
			units = units[:5000]
		}
		value.Summary = string(utf16.Decode(units))
	}
	w.active[id] = value
}

// work 是唯一队列消费者，保证全局串行；失败只将本版置failed并继续后续任务，不执行无界重试。
func (w *PhotoEditWriter) work() {
	defer close(w.done)
	for {
		w.mu.Lock()
		if w.ctx.Err() != nil {
			w.active = map[string]domain.PhotoEditProgress{}
			w.queue = nil
			w.mu.Unlock()
			return
		}
		if len(w.queue) == 0 {
			w.mu.Unlock()
			select {
			case <-w.ctx.Done():
			case <-w.notify:
			}
			continue
		}
		task := w.queue[0]
		w.queue = w.queue[1:]
		w.mu.Unlock()
		w.updateProgress(task.row.ID, "preparing", "")
		e := w.analysis.AnalyzePhotoEdit(w.ctx, task.actor, task.row, func(stage, delta string) { w.updateProgress(task.row.ID, stage, delta) })
		state := "ready"
		if e != nil {
			state = "failed"
		}
		if _, e = w.service.versions.SetPhotoEditVersionState(w.ctx, task.row.ID, state); e != nil && state == "ready" {
			_, _ = w.service.versions.SetPhotoEditVersionState(w.ctx, task.row.ID, "failed")
		}
		w.mu.Lock()
		delete(w.active, task.row.ID)
		w.mu.Unlock()
	}
}
