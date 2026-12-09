package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
)

// WorkerLibraryLifecycle 拥有Library原ConfigInit/Update/shutdown职责，借用业务/队列/factory，接管cron与领导锁关闭。
// 配置和重建串行；Close先取消自有root再等待配置锁，避免晚到监听在关闭后重新注册。
type WorkerLibraryLifecycle struct {
	body                                        *WorkerLibrary
	store                                       ports.WorkerLibraryLifecycleStore
	factory                                     ports.WorkerLibraryWatchFactory
	cron                                        ports.WorkerLibraryLifecycleCron
	jobs                                        ports.WorkerLibraryJobs
	options                                     ports.WorkerLibraryLifecycleOptions
	mutex                                       sync.Mutex
	root                                        context.Context
	cancel                                      context.CancelFunc
	initialized, leader, watchLibraries, closed bool
	closeErr                                    error
	watchers                                    []ports.WorkerLibraryWatcher
}

// WorkerLibraryLifecycleEnvironment 保留原进程环境，不修改共享config或引入新的默认目录。
func WorkerLibraryLifecycleEnvironment() ports.WorkerLibraryLifecycleOptions {
	return ports.WorkerLibraryLifecycleOptions{ManualScanOnly: os.Getenv("IMMICH_FORK_LIBRARY_SCAN_MODE") == "manual", DirectoryRoot: os.Getenv("IMMICH_FORK_LIBRARY_WATCH_ROOT"), DirectoryRootsSetting: os.Getenv("IMMICH_FORK_LIBRARY_WATCH_ROOTS"), DirectoryStateRoot: os.Getenv("IMMICH_FORK_LIBRARY_WATCH_STATE_DIR")}
}

// NewWorkerLibraryLifecycle 借用业务与生产者，接管独立store/cron生命周期；构造不抢领导锁、不读库、不启动watch。
func NewWorkerLibraryLifecycle(body *WorkerLibrary, store ports.WorkerLibraryLifecycleStore, factory ports.WorkerLibraryWatchFactory, cron ports.WorkerLibraryLifecycleCron, jobs ports.WorkerLibraryJobs, options ports.WorkerLibraryLifecycleOptions) (*WorkerLibraryLifecycle, error) {
	if body == nil || store == nil || factory == nil || cron == nil || jobs == nil {
		return nil, errors.New("library lifecycle dependencies required")
	}
	root, cancel := context.WithCancel(context.Background())
	return &WorkerLibraryLifecycle{body: body, store: store, factory: factory, cron: cron, jobs: jobs, options: options, root: root, cancel: cancel, watchers: []ports.WorkerLibraryWatcher{}}, nil
}

// workerLibraryLifecyclePolicy 是已解析系统配置中原library字段，cron即使暂停也须通过原表达式校验。
type workerLibraryLifecyclePolicy struct {
	Watch struct {
		Enabled bool `json:"enabled"`
	} `json:"watch"`
	Scan struct {
		Enabled        bool   `json:"enabled"`
		CronExpression string `json:"cronExpression"`
	} `json:"scan"`
}

// workerLibraryLifecycleSnapshot 只读配置快照，不回查API缓存，不在此补造默认配置。
func workerLibraryLifecycleSnapshot(snapshot map[string]any) (workerLibraryLifecyclePolicy, error) {
	var policy workerLibraryLifecyclePolicy
	value, ok := snapshot["library"]
	if !ok {
		return policy, errors.New("library configuration missing")
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return policy, err
	}
	err = json.Unmarshal(raw, &policy)
	return policy, err
}

// Initialize 对应原ConfigInit：仅首次try1337领导者创建cron与watch，跟随者不轮询抢锁或生产启动扫描。
func (s *WorkerLibraryLifecycle) Initialize(ctx context.Context, snapshot map[string]any) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.closed {
		return errors.New("library lifecycle closed")
	}
	if s.initialized {
		return nil
	}
	// 初始化ctx必须覆盖整个角色；把监听/枚举绑定到它，退出时无需等持锁初始化完成才取消。
	s.cancel()
	s.root, s.cancel = context.WithCancel(ctx)
	policy, err := workerLibraryLifecycleSnapshot(snapshot)
	if err != nil {
		return err
	}
	s.leader, err = s.store.TryWorkerLibraryLifecycleLeadership(s.root)
	if err != nil {
		return err
	}
	s.initialized = true
	s.watchLibraries = s.leader && policy.Watch.Enabled && !s.options.ManualScanOnly
	if !s.leader {
		return nil
	}
	if err = s.configure(policy); err != nil {
		return err
	}
	if s.watchLibraries || s.options.DirectoryRoot != "" || s.options.DirectoryRootsSetting != "" {
		return s.refreshLocked()
	}
	return nil
}

// configure 保留LibraryScan开关/表达式，manual仍校验cron但不自动运行；tick直接进入真实原队列协议。
func (s *WorkerLibraryLifecycle) configure(policy workerLibraryLifecyclePolicy) error {
	return s.cron.ConfigureWorkerLibraryLifecycle(s.root, policy.Scan.CronExpression, policy.Scan.Enabled && !s.options.ManualScanOnly, func(ctx context.Context) error {
		return s.jobs.QueueWorkerLibrary(ctx, []ports.WorkerLibraryDispatch{{Name: "LibraryScanQueueAll"}})
	})
}

// Update 对应原ConfigUpdate：领导者先更新cron，只在有效普通watch开关变化时重建监听，不引入新库事件。
func (s *WorkerLibraryLifecycle) Update(ctx context.Context, snapshot map[string]any) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.closed {
		return errors.New("library lifecycle closed")
	}
	if !s.initialized || !s.leader {
		return nil
	}
	policy, err := workerLibraryLifecycleSnapshot(snapshot)
	if err != nil {
		return err
	}
	if err = s.configure(policy); err != nil {
		return err
	}
	watch := policy.Watch.Enabled && !s.options.ManualScanOnly
	if watch == s.watchLibraries {
		return nil
	}
	s.watchLibraries = watch
	return s.refreshLocked()
}

// Refresh 显式重建当前模式，保持普通watchAll和目录试点原行为，不自动监听LibraryCreate/Update/Delete。
func (s *WorkerLibraryLifecycle) Refresh(ctx context.Context) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.closed {
		return errors.New("library lifecycle closed")
	}
	if !s.initialized || !s.leader {
		return nil
	}
	return s.refreshLocked()
}

// closeWatchers 精确关闭本对象拥有的监听，等待在途生产完成，不清空Redis作业或消费已有任务。
func (s *WorkerLibraryLifecycle) closeWatchers() error {
	var err error
	for _, watcher := range s.watchers {
		err = errors.Join(err, watcher.Close())
	}
	s.watchers = []ports.WorkerLibraryWatcher{}
	return err
}

// workerLibraryLifecycleRoots 保留all/JSON/legacy解析及去重/去嵌套顺序，任何非法配置都拒绝扩大范围。
func workerLibraryLifecycleRoots(setting, legacy string, imports []string) ([]string, error) {
	roots := []string{}
	if setting == "all" {
		roots = imports
	} else if setting != "" {
		if err := json.Unmarshal([]byte(setting), &roots); err != nil {
			return nil, err
		}
		if roots == nil {
			return nil, errors.New("Library directory watch roots must be absolute paths")
		}
	} else if legacy != "" {
		roots = []string{legacy}
	}
	normalized := []string{}
	seen := map[string]bool{}
	for _, root := range roots {
		if !filepath.IsAbs(root) {
			return nil, errors.New("Library directory watch roots must be absolute paths")
		}
		root = filepath.Clean(root)
		if !seen[root] {
			seen[root] = true
			normalized = append(normalized, root)
		}
	}
	result := []string{}
	for _, root := range normalized {
		nested := false
		for _, parent := range normalized {
			if parent != root && libraryWithin(parent, root) {
				nested = true
				break
			}
		}
		if !nested {
			result = append(result, root)
		}
	}
	return result, nil
}

// refreshLocked 在配置互斥内重建并拥有全部句柄；目录监听失败按原日志保留其它根，普通监听失败仍阻止本轮。
func (s *WorkerLibraryLifecycle) refreshLocked() error {
	if err := s.closeWatchers(); err != nil {
		return err
	}
	libraries, err := s.store.WorkerLibraries(s.root, false)
	if err != nil {
		return err
	}
	if s.watchLibraries {
		for _, library := range libraries {
			if len(library.ImportPaths) == 0 {
				continue
			}
			id := library.ID
			watch, err := s.factory.WatchWorkerLibrary(s.root, library, func(ctx context.Context, path string, deleted bool) error {
				name := "LibrarySyncFiles"
				if deleted {
					name = "LibraryRemoveAsset"
				}
				return s.jobs.QueueWorkerLibrary(ctx, []ports.WorkerLibraryDispatch{{Name: name, Data: ports.WorkerLibraryJob{LibraryID: id, Paths: []string{path}}}})
			})
			if err != nil {
				return err
			}
			s.watchers = append(s.watchers, watch)
		}
		return s.root.Err()
	}
	imports := []string{}
	for _, library := range libraries {
		imports = append(imports, library.ImportPaths...)
	}
	roots, err := workerLibraryLifecycleRoots(s.options.DirectoryRootsSetting, s.options.DirectoryRoot, imports)
	if err != nil {
		return err
	}
	s.body.SetWorkerLibraryDirectoryRoots(roots)
	for _, root := range roots {
		matches := []ports.WorkerLibrary{}
		for _, library := range libraries {
			allowed, e := s.body.libraryDirectoryAllowed(s.root, library, root, root)
			if e != nil {
				return e
			}
			if allowed {
				matches = append(matches, library)
			}
		}
		if len(matches) != 1 {
			slog.Warn("Library directory watch requires exactly one matching external library")
			continue
		}
		id := matches[0].ID
		journal := ""
		if s.options.DirectoryStateRoot != "" {
			digest := sha256.Sum256([]byte(root))
			journal = filepath.Join(s.options.DirectoryStateRoot, hex.EncodeToString(digest[:])+".json")
		}
		watch, e := s.factory.WatchWorkerLibraryDirectories(s.root, root, matches[0].ExclusionPatterns, journal, s.options.ManualScanOnly, func(ctx context.Context, change ports.WorkerLibraryWatchChange) error {
			return s.jobs.QueueWorkerLibrary(ctx, []ports.WorkerLibraryDispatch{{Name: "LibrarySyncFiles", Data: ports.WorkerLibraryJob{LibraryID: id, Paths: change.Paths, DirectoryWatch: &ports.WorkerLibraryDirectoryScope{Root: root, Directories: change.Directories}}}})
		})
		if e != nil {
			slog.Error("Library directory watch failed to start", "error", e)
			continue
		}
		s.watchers = append(s.watchers, watch)
		if !s.options.ManualScanOnly {
			if e = s.jobs.QueueWorkerLibrary(s.root, []ports.WorkerLibraryDispatch{{Name: "LibrarySyncFiles", Data: ports.WorkerLibraryJob{LibraryID: id, Paths: []string{}, DirectoryWatch: &ports.WorkerLibraryDirectoryScope{Root: root, Directories: []string{root}}}}}); e != nil {
				slog.Error("Library directory watch failed to start", "error", e)
			}
		}
	}
	return s.root.Err()
}

// Close 对应角色shutdown：先取消自有后台上下文，再停止cron、watch并释放1337，重复关闭返回同一结果。
func (s *WorkerLibraryLifecycle) Close() error {
	s.cancel()
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.closed {
		return s.closeErr
	}
	s.closed = true
	s.closeErr = errors.Join(s.cron.Close(), s.closeWatchers(), s.store.Close())
	return s.closeErr
}
