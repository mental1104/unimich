package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// WorkerLibrary 迁移原8个Library业务主体，借用真实存储/只读文件/规则/队列/事件；不注册运行角色。
// roots仅由实际配置监听初始化更新，消费旧directoryWatch任务仍须重新验证当前scope和canonical根。
type WorkerLibrary struct {
	store   ports.WorkerLibraryStore
	files   ports.WorkerLibraryFiles
	matcher ports.WorkerLibraryMatcher
	jobs    ports.WorkerLibraryJobs
	events  ports.WorkerLibraryEvents
	options ports.WorkerLibraryOptions
	backup  func() (*string, error)
	clock   func() time.Time
	state   sync.RWMutex
	roots   []string
}

// NewWorkerLibrary 借用资源、backup配置读取器和毫秒clock；构造不读原片、不启动watch、不连接数据库。
// backup保留原按实际业务路径校验配置的时机；nil等价于未设置备份库，clock为nil时用time.Now。
func NewWorkerLibrary(store ports.WorkerLibraryStore, files ports.WorkerLibraryFiles, matcher ports.WorkerLibraryMatcher, jobs ports.WorkerLibraryJobs, events ports.WorkerLibraryEvents, options ports.WorkerLibraryOptions, backup func() (*string, error), clock func() time.Time) *WorkerLibrary {
	if backup == nil {
		backup = func() (*string, error) { return nil, nil }
	}
	if clock == nil {
		clock = time.Now
	}
	return &WorkerLibrary{store: store, files: files, matcher: matcher, jobs: jobs, events: events, options: options, backup: backup, clock: clock, roots: []string{}}
}

// SetWorkerLibraryDirectoryRoots 仅供原ConfigInit/Update路径登记当前解析范围，roots被复制，不借用可变调用方切片。
func (s *WorkerLibrary) SetWorkerLibraryDirectoryRoots(roots []string) {
	s.state.Lock()
	defer s.state.Unlock()
	s.roots = append([]string{}, roots...)
}

// hasDirectoryRoot 读取当前原目录试点名单；不能凭任务payload把外部库任意根升级为监听范围。
func (s *WorkerLibrary) hasDirectoryRoot(root string) bool {
	s.state.RLock()
	defer s.state.RUnlock()
	for _, candidate := range s.roots {
		if candidate == root {
			return true
		}
	}
	return false
}

// libraryNow 保留原JS Date毫秒精度，数据库触发器自身时间不由本时钟改写。
func (s *WorkerLibrary) libraryNow() time.Time { return s.clock().Truncate(time.Millisecond) }

// libraryFingerprint 保留默认开启和显式false短路；关闭指纹时不强制校验未使用的备份配置。
func (s *WorkerLibrary) libraryFingerprint(library string) (bool, error) {
	if s.options.FingerprintScanDisabled {
		return false, nil
	}
	id, err := s.backup()
	if err != nil {
		return false, err
	}
	return id != nil && *id == library, nil
}

// libraryWithin 保留原isWithinDirectory的分隔符边界，不用于普通createLibraryMatcher的旧startsWith判断。
func libraryWithin(root, path string) bool {
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	return err == nil && (relative == "." || relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}

// inLibrary 在ctx下沿原普通前缀匹配和nocase排除；前缀邻居行为不在迁移中擅自收紧。
func (s *WorkerLibrary) inLibrary(ctx context.Context, paths, exclusions []string, path string) (bool, error) {
	inside := false
	for _, root := range paths {
		if strings.HasPrefix(path, root) {
			inside = true
			break
		}
	}
	if !inside {
		return false, nil
	}
	excluded, err := s.matcher.MatchWorkerLibrary(ctx, path, exclusions, false)
	return !excluded, err
}

// libraryParallel 执行原Promise.all独立提交；返回首个错误前等待在途动作结束，不在释放借用资源后继续写库。
func libraryParallel(actions []func() error) error {
	var pending sync.WaitGroup
	results := make(chan error, len(actions))
	for _, action := range actions {
		pending.Add(1)
		go func() { defer pending.Done(); results <- action() }()
	}
	pending.Wait()
	close(results)
	for err := range results {
		if err != nil {
			return err
		}
	}
	return nil
}

// libraryEach 在ctx下以有限文件I/O并发完成所有items，不因一项正常库坏文件而丢掉其余候选；回调负责原错误策略。
// libuv原文件I/O有线程池，Go限制4个在途读取，避免10000条任务变成10000个阻塞OS线程。
func libraryEach[T any](ctx context.Context, items []T, visit func(T) error) error {
	indices := make(chan int)
	var pending sync.WaitGroup
	results := make(chan error, len(items))
	for worker := 0; worker < min(4, len(items)); worker++ {
		pending.Add(1)
		go func() {
			defer pending.Done()
			for index := range indices {
				if ctx.Err() != nil {
					results <- ctx.Err()
					continue
				}
				results <- visit(items[index])
			}
		}()
	}
	for index := range items {
		indices <- index
	}
	close(indices)
	pending.Wait()
	close(results)
	for err := range results {
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

// HandleWorkerJob 精确分派清单中8个原任务；无payload的两个原入口忽略data，不把它们误当成文件导入。
func (s *WorkerLibrary) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "library" {
		return "", errors.New("unsupported worker library job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	switch job.Name {
	case "LibraryDeleteCheck":
		return s.libraryDeleteCheck(ctx)
	case "LibraryScanQueueAll":
		return s.libraryScanAll(ctx)
	}
	switch job.Name {
	case "LibraryDelete", "LibrarySyncFiles", "LibrarySyncFilesQueueAll", "LibrarySyncAssets", "LibraryScanAssetsQueueAll", "LibraryRemoveAsset":
	default:
		return "", errors.New("unsupported worker library job")
	}
	var data ports.WorkerLibraryJob
	if err := json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	switch job.Name {
	case "LibraryDelete":
		return s.libraryDelete(ctx, data)
	case "LibrarySyncFiles":
		if data.DirectoryWatch != nil {
			return s.libraryDirectorySync(ctx, job.ID, data, *data.DirectoryWatch)
		}
		return s.libraryImport(ctx, data)
	case "LibrarySyncFilesQueueAll":
		return s.libraryQueueFiles(ctx, data)
	case "LibrarySyncAssets":
		return s.librarySyncAssets(ctx, data)
	case "LibraryScanAssetsQueueAll":
		return s.libraryQueueAssets(ctx, data)
	case "LibraryRemoveAsset":
		return s.libraryRemoveAsset(ctx, data)
	}
	return "", errors.New("unsupported worker library job")
}

// libraryDeleteCheck 读取原全部待删库，一次addBulk；无待删库不访问Redis。
func (s *WorkerLibrary) libraryDeleteCheck(ctx context.Context) (domain.WorkerJobOutcome, error) {
	libraries, err := s.store.WorkerDeletedLibraries(ctx)
	if err != nil {
		return "", err
	}
	jobs := make([]ports.WorkerLibraryDispatch, len(libraries))
	for i, library := range libraries {
		jobs[i] = ports.WorkerLibraryDispatch{Name: "LibraryDelete", Data: ports.WorkerLibraryJob{ID: library.ID}}
	}
	if len(jobs) > 0 {
		if err = s.jobs.QueueWorkerLibrary(ctx, jobs); err != nil {
			return "", err
		}
	}
	return domain.WorkerJobSuccess, nil
}

// libraryScanAll 先单独生产DeleteCheck，再按原两次批次派发包含已删除库的文件扫描与资产扫描。
func (s *WorkerLibrary) libraryScanAll(ctx context.Context) (domain.WorkerJobOutcome, error) {
	if err := s.jobs.QueueWorkerLibrary(ctx, []ports.WorkerLibraryDispatch{{Name: "LibraryDeleteCheck"}}); err != nil {
		return "", err
	}
	libraries, err := s.store.WorkerLibraries(ctx, true)
	if err != nil {
		return "", err
	}
	for _, name := range []string{"LibrarySyncFilesQueueAll", "LibraryScanAssetsQueueAll"} {
		jobs := make([]ports.WorkerLibraryDispatch, len(libraries))
		for i, library := range libraries {
			jobs[i] = ports.WorkerLibraryDispatch{Name: name, Data: ports.WorkerLibraryJob{ID: library.ID}}
		}
		if err = s.jobs.QueueWorkerLibrary(ctx, jobs); err != nil {
			return "", err
		}
	}
	return domain.WorkerJobSuccess, nil
}

// libraryDelete 标记全部库资产后按10000条生产deleteOnDisk:false；只在原流为空时移除库行。
func (s *WorkerLibrary) libraryDelete(ctx context.Context, data ports.WorkerLibraryJob) (domain.WorkerJobOutcome, error) {
	if err := s.store.MarkWorkerLibraryDeleted(ctx, data.ID, s.libraryNow()); err != nil {
		return "", err
	}
	batch := make([]string, 0, 10000)
	hasAssets := false
	for id, err := range s.store.WorkerLibraryAssetIDs(ctx, data.ID) {
		if err != nil {
			return "", err
		}
		hasAssets = true
		batch = append(batch, id)
		if len(batch) == 10000 {
			if err = s.jobs.QueueWorkerLibraryAssetDeletes(ctx, batch); err != nil {
				return "", err
			}
			batch = make([]string, 0, 10000)
		}
	}
	if len(batch) > 0 {
		if err := s.jobs.QueueWorkerLibraryAssetDeletes(ctx, batch); err != nil {
			return "", err
		}
	}
	if !hasAssets {
		if err := s.store.DeleteWorkerLibrary(ctx, data.ID); err != nil {
			return "", err
		}
	}
	return domain.WorkerJobSuccess, nil
}

// libraryRemoveAsset 保留普通watch unlink逐路径删除登记，既不检查MIME也不删除外部原片；失败保留此前提交。
func (s *WorkerLibrary) libraryRemoveAsset(ctx context.Context, data ports.WorkerLibraryJob) (domain.WorkerJobOutcome, error) {
	for _, path := range data.Paths {
		asset, err := s.store.WorkerLibraryPathAsset(ctx, data.LibraryID, path)
		if err != nil {
			return "", err
		}
		if asset != nil {
			if err = s.store.RemoveWorkerLibraryAsset(ctx, asset.ID); err != nil {
				return "", err
			}
		}
	}
	return domain.WorkerJobSuccess, nil
}

// libraryQueueFiles 验证配置根后真实walk，10000条筛新并单条派发；全部成功后才独立提交refreshedAt。
func (s *WorkerLibrary) libraryQueueFiles(ctx context.Context, data ports.WorkerLibraryJob) (domain.WorkerJobOutcome, error) {
	library, err := s.store.WorkerLibrary(ctx, data.ID)
	if err != nil {
		return "", err
	}
	if library == nil {
		return domain.WorkerJobSkipped, nil
	}
	roots := []string{}
	for _, root := range library.ImportPaths {
		validation, validateErr := s.files.ValidateLibraryPath(ctx, root)
		if validateErr != nil {
			return "", validateErr
		}
		if validation.Valid {
			roots = append(roots, filepath.Clean(root))
		}
	}
	if len(roots) == 0 {
		return domain.WorkerJobSkipped, nil
	}
	count := 0
	for batch, walkErr := range s.files.WalkWorkerLibrary(ctx, roots, library.ExclusionPatterns, 10000) {
		if walkErr != nil {
			return "", walkErr
		}
		count += len(batch)
		fresh, filterErr := s.store.FilterWorkerLibraryNewPaths(ctx, library.ID, batch)
		if filterErr != nil {
			return "", filterErr
		}
		if len(fresh) > 0 {
			if err = s.jobs.QueueWorkerLibrary(ctx, []ports.WorkerLibraryDispatch{{Name: "LibrarySyncFiles", Data: ports.WorkerLibraryJob{LibraryID: library.ID, Paths: fresh, ProgressCounter: count}}}); err != nil {
				return "", err
			}
		}
	}
	if err = s.store.RefreshWorkerLibrary(ctx, library.ID, s.libraryNow()); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}

// libraryQueueAssets 先用同连接游标离线范围外资产，再按原包含全部状态的流派发检查，不把库缺失当成功扫描。
func (s *WorkerLibrary) libraryQueueAssets(ctx context.Context, data ports.WorkerLibraryJob) (domain.WorkerJobOutcome, error) {
	library, err := s.store.WorkerLibrary(ctx, data.ID)
	if err != nil {
		return "", err
	}
	if library == nil {
		return domain.WorkerJobSkipped, nil
	}
	count, err := s.store.WorkerLibraryAssetCount(ctx, library.ID)
	if err != nil {
		return "", err
	}
	if count == 0 {
		return domain.WorkerJobSuccess, nil
	}
	affected, err := s.store.OfflineWorkerLibraryOutsideScope(ctx, library.ID, func(path string) (bool, error) {
		return s.inLibrary(ctx, library.ImportPaths, library.ExclusionPatterns, path)
	}, s.libraryNow())
	if err != nil {
		return "", err
	}
	if affected == count {
		return domain.WorkerJobSuccess, nil
	}
	batch := make([]string, 0, 10000)
	progress := 0
	queue := func() error {
		if len(batch) == 0 {
			return nil
		}
		progress += len(batch)
		return s.jobs.QueueWorkerLibrary(ctx, []ports.WorkerLibraryDispatch{{Name: "LibrarySyncAssets", Data: ports.WorkerLibraryJob{LibraryID: library.ID, ImportPaths: library.ImportPaths, ExclusionPatterns: library.ExclusionPatterns, AssetIDs: batch, ProgressCounter: progress, TotalAssets: int(count)}}})
	}
	for id, streamErr := range s.store.WorkerLibraryAssetIDs(ctx, library.ID) {
		if streamErr != nil {
			return "", streamErr
		}
		batch = append(batch, id)
		if len(batch) == 10000 {
			if err = queue(); err != nil {
				return "", err
			}
			batch = make([]string, 0, 10000)
		}
	}
	if err = queue(); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}

// libraryQueueMetadata 保留原force:true账本准入和稳定id恢复，payload不额外添加assetType/source。
func (s *WorkerLibrary) libraryQueueMetadata(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	accepted, err := s.store.QueueWorkerMetadataTasks(ctx, ids, true, s.libraryNow())
	if err != nil {
		return err
	}
	selected := map[string]bool{}
	for _, id := range accepted {
		selected[id] = true
	}
	kept := []string{}
	for _, id := range ids {
		if selected[id] {
			kept = append(kept, id)
		}
	}
	if err = s.jobs.QueueWorkerLibraryMetadata(ctx, kept); err != nil {
		for _, id := range kept {
			_ = s.store.FailWorkerMetadataTask(ctx, id, err)
		}
		return err
	}
	return nil
}

// libraryWarn 保留原允许继续的文件/可选hash错误诊断，不在普通日志中序列化资产正文。
func libraryWarn(message string, err error) { slog.Warn(message, "error", err) }
