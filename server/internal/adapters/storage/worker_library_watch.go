package storage

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"golang.org/x/sys/unix"
)

// WorkerLibraryWatchFiles 使用真实Linux inode通知；目录试点只读原片，把未确认事件原子保存在独立journal。
// matcher为借用资源，调用方在所有Close返回之后才能释放；构造不扫描或生产任务。
type WorkerLibraryWatchFiles struct{ Matcher ports.WorkerLibraryMatcher }

// workerLibraryWatchRecord 是原pending Map的单条修订，重新观察同一路径时替换序号并移到队尾。
type workerLibraryWatchRecord struct {
	Path      string `json:"path"`
	Deadline  int64  `json:"deadline"`
	Directory bool   `json:"directory"`
	Sequence  uint64 `json:"-"`
	Emit      bool   `json:"-"`
}

// workerLibraryWatchNotice 是内核已发生事件；不以扫描推测替代遗漏的文件通知。
type workerLibraryWatchNotice struct {
	Path string
	Mask uint32
}

// workerLibraryWatchAck 仅在真实队列回调完成后确认本批修订；新事件不能被旧确认删除。
type workerLibraryWatchAck struct {
	Records []workerLibraryWatchRecord
	Err     error
}

// workerLibraryLinuxWatch 拥有fd、事件循环和未提交journal；Close幂等并等待自己的生产回调结束。
type workerLibraryLinuxWatch struct {
	cancel  context.CancelFunc
	done    chan struct{}
	once    sync.Once
	mutex   sync.Mutex
	failure error
}

// Close 停止接收、保存待办并等待在途回调；不清空Redis或删除任何外部原片。
func (w *workerLibraryLinuxWatch) Close() error {
	w.once.Do(w.cancel)
	<-w.done
	w.mutex.Lock()
	defer w.mutex.Unlock()
	return w.failure
}

// workerLibraryWatchMissing 仅把确实消失的目录视作可重建，其它权限/I/O错误保持失败。
func workerLibraryWatchMissing(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ENOTDIR)
}

// workerLibraryWatchWithin 检查分隔符边界，避免把同名前缀邻居写进试点journal。
func workerLibraryWatchWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// workerLibraryWatchAllowed 根据原普通/目录规则逐级检查排除，目录试点额外跳过隐藏组件。
func (s WorkerLibraryWatchFiles) workerLibraryWatchAllowed(ctx context.Context, root, path string, patterns []string, directory bool) (bool, error) {
	if !workerLibraryWatchWithin(root, path) {
		return false, nil
	}
	for current := path; current != root && current != filepath.Dir(current); current = filepath.Dir(current) {
		if directory && strings.HasPrefix(filepath.Base(current), ".") {
			return false, nil
		}
		for _, candidate := range []string{current, current + "/"} {
			excluded, err := s.Matcher.MatchWorkerLibrary(ctx, candidate, patterns, directory)
			if err != nil || excluded {
				return false, err
			}
		}
	}
	return true, nil
}

// WatchWorkerLibraryDirectories 注册canonical目录试点；manual只恢复已观察事件，不产生启动整树同步。
func (s WorkerLibraryWatchFiles) WatchWorkerLibraryDirectories(ctx context.Context, root string, patterns []string, journal string, manual bool, submit func(context.Context, ports.WorkerLibraryWatchChange) error) (ports.WorkerLibraryWatcher, error) {
	return s.workerLibraryWatch(ctx, []string{root}, patterns, journal, true, manual, submit, nil)
}

// WatchWorkerLibrary 注册普通非轮询监听；新建/修改只生产支持的媒体，unlink保留原不检查MIME的删除语义。
func (s WorkerLibraryWatchFiles) WatchWorkerLibrary(ctx context.Context, library ports.WorkerLibrary, submit func(context.Context, string, bool) error) (ports.WorkerLibraryWatcher, error) {
	return s.workerLibraryWatch(ctx, library.ImportPaths, library.ExclusionPatterns, "", false, false, nil, submit)
}

// workerLibraryWatch 建立内核监听、journal与单个quiet timer；失败不遗留fd或后台协程。
func (s WorkerLibraryWatchFiles) workerLibraryWatch(parent context.Context, roots, patterns []string, journal string, directory, manual bool, submit func(context.Context, ports.WorkerLibraryWatchChange) error, single func(context.Context, string, bool) error) (ports.WorkerLibraryWatcher, error) {
	if s.Matcher == nil {
		return nil, errors.New("worker library watcher matcher missing")
	}
	for _, root := range roots {
		if !filepath.IsAbs(root) || filepath.Clean(root) != root {
			return nil, errors.New("Library directory watch roots must be absolute paths")
		}
	}
	var restored []workerLibraryWatchRecord
	if journal != "" {
		raw, e := os.ReadFile(journal)
		if e == nil {
			var entries []struct {
				Path      *string  `json:"path"`
				Deadline  *float64 `json:"deadline"`
				Directory *bool    `json:"directory"`
			}
			if e = json.Unmarshal(raw, &entries); e != nil {
				return nil, e
			}
			if entries == nil {
				return nil, errors.New("invalid library watch journal")
			}
			for _, entry := range entries {
				if entry.Path == nil || entry.Deadline == nil || entry.Directory == nil {
					return nil, errors.New("invalid library watch journal")
				}
				restored = append(restored, workerLibraryWatchRecord{Path: *entry.Path, Directory: *entry.Directory})
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
	}
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "worker-library-inotify")
	ctx, cancel := context.WithCancel(parent)
	watch := &workerLibraryLinuxWatch{cancel: cancel, done: make(chan struct{})}
	readErrors := make(chan error, 1)
	readerDone := make(chan struct{})
	watches := map[int32][]string{}
	registered := map[string]int32{}
	parents := map[int32]bool{}
	known := map[string]os.FileInfo{}
	// add 记录同inode的所有别名，普通监听跟随符号链接时仍对每个词法路径生产事件。
	add := func(path string, parent bool) error {
		wd, addErr := unix.InotifyAddWatch(fd, path, unix.IN_CREATE|unix.IN_MODIFY|unix.IN_CLOSE_WRITE|unix.IN_ATTRIB|unix.IN_MOVED_FROM|unix.IN_MOVED_TO|unix.IN_DELETE|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF)
		if addErr != nil {
			return addErr
		}
		key := int32(wd)
		if _, ok := registered[path]; !ok {
			watches[key] = append(watches[key], path)
			registered[path] = key
		}
		if parent {
			parents[key] = true
		}
		return nil
	}
	var enroll func(string, map[string]bool) error
	// enroll 在枚举子项前注册目录inode；目录试点拒绝链接，普通模式按祖先realpath阻止链接环。
	enroll = func(path string, ancestors map[string]bool) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		stat, e := os.Lstat(path)
		if e != nil {
			return e
		}
		if directory && stat.Mode()&os.ModeSymlink != 0 {
			return errors.New("Library directory watch found a symbolic link")
		}
		real, e := filepath.EvalSymlinks(path)
		if e != nil {
			return e
		}
		if directory && real != path {
			return errors.New("Library directory watch found a symbolic link")
		}
		actual, e := os.Stat(path)
		if e != nil {
			return e
		}
		if !actual.IsDir() {
			return errors.New("Library directory watch root must be a directory")
		}
		if _, exists := registered[path]; exists && os.SameFile(known[path], actual) {
			return nil
		}
		if ancestors[real] {
			return nil
		}
		next := make(map[string]bool, len(ancestors)+1)
		for k, v := range ancestors {
			next[k] = v
		}
		next[real] = true
		if e = add(path, false); e != nil {
			return e
		}
		known[path] = actual
		entries, e := os.ReadDir(path)
		if e != nil {
			return e
		}
		for _, entry := range entries {
			if e := ctx.Err(); e != nil {
				return e
			}
			// 目录试点只注册目录inode；普通文件仍由父目录事件识别，不在启动时逐张匹配/Stat照片。
			// IsDir使用ReadDir提供的类型（未知类型由Go解析），不漏目录，也不跟随被原策略排除的链接。
			if directory && !entry.IsDir() {
				continue
			}
			candidate := filepath.Join(path, entry.Name())
			allowed, e := s.workerLibraryWatchAllowed(ctx, path, candidate, patterns, directory)
			if e != nil {
				return e
			}
			if !allowed {
				continue
			}
			if directory && entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			st, e := os.Stat(candidate)
			if workerLibraryWatchMissing(e) {
				continue
			}
			if e != nil {
				return e
			}
			if st.IsDir() {
				if e = enroll(candidate, next); e != nil && !workerLibraryWatchMissing(e) {
					return e
				}
			}
		}
		return nil
	}
	for _, root := range roots {
		if err = enroll(root, map[string]bool{}); err != nil {
			file.Close()
			cancel()
			return nil, err
		}
		if directory {
			if err = add(filepath.Dir(root), true); err != nil {
				file.Close()
				cancel()
				return nil, err
			}
		}
	}
	// read 只解码内核消息；目录映射由事件循环持有，因此发送wd与相对名而不竞争map。
	type nativeEvent struct {
		wd   int32
		mask uint32
		name string
	}
	native := make(chan nativeEvent, 4096)
	go func() {
		defer close(readerDone)
		buffer := make([]byte, 64*1024)
		for {
			n, e := file.Read(buffer)
			if e != nil {
				if ctx.Err() == nil {
					select {
					case readErrors <- e:
					default:
					}
				}
				return
			}
			for offset := 0; offset+16 <= n; {
				wd := int32(binary.NativeEndian.Uint32(buffer[offset:]))
				mask := binary.NativeEndian.Uint32(buffer[offset+4:])
				length := int(binary.NativeEndian.Uint32(buffer[offset+12:]))
				if offset+16+length > n {
					select {
					case readErrors <- errors.New("truncated inotify event"):
					default:
					}
					return
				}
				name := strings.TrimRight(string(buffer[offset+16:offset+16+length]), "\x00")
				select {
				case native <- nativeEvent{wd, mask, name}:
				case <-ctx.Done():
					return
				}
				offset += 16 + length
			}
		}
	}()
	// loop 独占pending/监听映射；提交异步进行，期间继续接收同路径新修订。
	go func() {
		defer close(watch.done)
		defer func() { cancel(); file.Close(); <-readerDone }()
		pending := map[string]workerLibraryWatchRecord{}
		var sequence uint64
		inflight := false
		acks := make(chan workerLibraryWatchAck, 1)
		timer := time.NewTimer(time.Hour)
		if !timer.Stop() {
			<-timer.C
		}
		defer timer.Stop()
		recovery := time.NewTicker(5 * time.Second)
		defer recovery.Stop()
		// fail 记录资源错误但不把未提交的真实变化伪装为已确认。
		fail := func(e error) {
			watch.mutex.Lock()
			watch.failure = errors.Join(watch.failure, e)
			watch.mutex.Unlock()
			slog.Warn("worker library watcher failed", "error", e)
		}
		// persist 用0600临时文件+fsync+rename保存原journal结构，目录外的内容永远不被写入。
		persist := func() error {
			if journal == "" {
				return nil
			}
			values := make([]workerLibraryWatchRecord, 0, len(pending))
			for _, record := range pending {
				values = append(values, record)
			}
			sort.Slice(values, func(i, j int) bool { return values[i].Sequence < values[j].Sequence })
			raw, e := json.Marshal(values)
			if e != nil {
				return e
			}
			if e = os.MkdirAll(filepath.Dir(journal), 0700); e != nil {
				return e
			}
			f, e := os.OpenFile(journal+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
			if e != nil {
				return e
			}
			if _, e = f.Write(raw); e == nil {
				e = f.Sync()
			}
			e = errors.Join(e, f.Close())
			if e != nil {
				return e
			}
			return os.Rename(journal+".tmp", journal)
		}
		// accepted 校验某条观察/恢复事件属于当前根，排除规则失败时保留错误而不降级为全库扫描。
		accepted := func(path string) (bool, error) {
			for _, root := range roots {
				allowed, e := s.workerLibraryWatchAllowed(ctx, root, path, patterns, directory)
				if e != nil || allowed {
					return allowed, e
				}
			}
			return false, nil
		}
		// mark 更新顺序与quiet期限，每次观察持久化；失败留在内存等待恢复重试。
		mark := func(path string, isDir bool) {
			if directory && manual && path == roots[0] {
				return
			}
			allowed, e := accepted(path)
			if e != nil {
				fail(e)
				return
			}
			if !allowed {
				return
			}
			isDir = isDir || pending[path].Directory
			sequence++
			pending[path] = workerLibraryWatchRecord{Path: path, Directory: isDir, Deadline: time.Now().Add(5 * time.Second).UnixMilli(), Sequence: sequence}
			if e = persist(); e != nil {
				fail(e)
			}
		}
		for _, record := range restored {
			if record.Path != roots[0] {
				mark(record.Path, record.Directory)
			}
		}
		// arm 只有存在未确认事件且无在途提交时才启动一个最早期限timer，不进行空闲路径轮询。
		arm := func() {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			if inflight || len(pending) == 0 {
				return
			}
			deadline := int64(1<<63 - 1)
			for _, record := range pending {
				if record.Deadline < deadline {
					deadline = record.Deadline
				}
			}
			delay := time.Until(time.UnixMilli(deadline))
			if delay < 0 {
				delay = 0
			}
			timer.Reset(delay)
		}
		defer func() {
			if inflight {
				ack := <-acks
				for _, record := range ack.Records {
					if ack.Err == nil && pending[record.Path].Sequence == record.Sequence {
						delete(pending, record.Path)
					}
				}
			}
			if e := persist(); e != nil {
				fail(e)
			}
		}()
		arm()
		// observed 串行应用一条内核通知，不在自己的有界channel上阻塞发送。
		observed := func(notice workerLibraryWatchNotice) {
			isDir := notice.Mask&unix.IN_ISDIR != 0
			deleted := notice.Mask&(unix.IN_DELETE|unix.IN_MOVED_FROM|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF) != 0
			if !deleted {
				st, e := os.Lstat(notice.Path)
				if workerLibraryWatchMissing(e) {
					deleted = true
				} else if e != nil {
					fail(e)
					mark(notice.Path, isDir)
					arm()
					return
				} else {
					if directory && st.Mode()&os.ModeSymlink != 0 {
						return
					}
					if !directory {
						st, e = os.Stat(notice.Path)
						if e != nil {
							return
						}
					}
					isDir = st.IsDir()
				}
			}
			if isDir && !deleted {
				allowed, e := accepted(notice.Path)
				if e != nil {
					fail(e)
				} else if allowed {
					if e = enroll(notice.Path, map[string]bool{}); e != nil && !workerLibraryWatchMissing(e) {
						fail(e)
					}
				}
			}
			if directory {
				mark(notice.Path, isDir)
			} else if !isDir {
				allowed, e := accepted(notice.Path)
				if e != nil {
					fail(e)
				} else if allowed && (deleted || domain.MediaType(filepath.Ext(notice.Path)) != "") {
					if deleted {
						delete(pending, notice.Path)
						if e = single(ctx, notice.Path, true); e != nil {
							fail(e)
						}
					} else {
						mark(notice.Path, false)
					}
				}
			}
			arm()

		}
		for {
			select {
			case <-ctx.Done():
				return
			case e := <-readErrors:
				fail(e)
				return
			case event := <-native:
				if event.mask&unix.IN_Q_OVERFLOW != 0 {
					fail(errors.New("library inotify queue overflow"))
					return
				}
				paths := append([]string{}, watches[event.wd]...)
				if event.mask&unix.IN_IGNORED != 0 {
					for _, p := range paths {
						delete(registered, p)
						delete(known, p)
					}
					delete(watches, event.wd)
					delete(parents, event.wd)
					continue
				}
				for _, folder := range paths {
					if parents[event.wd] {
						for _, root := range roots {
							if filepath.Dir(root) == folder && event.name == filepath.Base(root) && event.mask&(unix.IN_MOVED_FROM|unix.IN_MOVED_TO|unix.IN_CREATE|unix.IN_DELETE) != 0 {
								for path, wd := range registered {
									if workerLibraryWatchWithin(root, path) {
										unix.InotifyRmWatch(fd, uint32(wd))
										delete(registered, path)
										delete(known, path)
										delete(watches, wd)
									}
								}
								if e := enroll(root, map[string]bool{}); e != nil && !workerLibraryWatchMissing(e) {
									fail(e)
								}
							}
						}
						continue
					}
					candidate := folder
					if event.name != "" {
						candidate = filepath.Join(folder, event.name)
					}
					observed(workerLibraryWatchNotice{candidate, event.mask})
				}
			case <-timer.C:
				records := []workerLibraryWatchRecord{}
				now := time.Now().UnixMilli()
				for _, record := range pending {
					if record.Deadline <= now {
						records = append(records, record)
					}
				}
				sort.Slice(records, func(i, j int) bool { return records[i].Sequence < records[j].Sequence })
				if len(records) > 128 {
					records = records[:128]
				}
				if directory {
					ready := records[:0]
					for _, record := range records {
						record.Emit = true
						st, e := os.Lstat(record.Path)
						if e != nil && !workerLibraryWatchMissing(e) {
							current := pending[record.Path]
							current.Deadline = time.Now().Add(5 * time.Second).UnixMilli()
							pending[record.Path] = current
							slog.Warn("worker library watch stat failed", "error", e)
							continue
						}
						if e == nil {
							if st.IsDir() {
								record.Directory = true
								if e = enroll(record.Path, map[string]bool{}); e != nil {
									current := pending[record.Path]
									current.Deadline = time.Now().Add(5 * time.Second).UnixMilli()
									pending[record.Path] = current
									continue
								}
							} else {
								record.Directory = false
								record.Emit = st.Mode().IsRegular() && domain.MediaType(filepath.Ext(record.Path)) != ""
							}
						} else if !record.Directory {
							record.Emit = domain.MediaType(filepath.Ext(record.Path)) != ""
						}
						ready = append(ready, record)
					}
					records = ready
				}
				if len(records) == 0 {
					arm()
					continue
				}
				inflight = true
				go func(batch []workerLibraryWatchRecord) {
					var e error
					if directory {
						changes := ports.WorkerLibraryWatchChange{Paths: []string{}, Directories: []string{}}
						for _, record := range batch {
							if !record.Emit {
								continue
							}
							if record.Directory {
								if !manual || record.Path != roots[0] {
									changes.Directories = append(changes.Directories, record.Path)
								}
							} else if domain.MediaType(filepath.Ext(record.Path)) != "" {
								changes.Paths = append(changes.Paths, record.Path)
							}
						}
						if len(changes.Paths)+len(changes.Directories) > 0 {
							e = submit(ctx, changes)
						}
					} else {
						for _, record := range batch {
							if e = single(ctx, record.Path, false); e != nil {
								break
							}
						}
					}
					acks <- workerLibraryWatchAck{batch, e}
				}(records)
			case ack := <-acks:
				inflight = false
				for _, record := range ack.Records {
					current, ok := pending[record.Path]
					if !ok || current.Sequence != record.Sequence {
						continue
					}
					if ack.Err == nil {
						delete(pending, record.Path)
					} else {
						current.Deadline = time.Now().Add(5 * time.Second).UnixMilli()
						pending[record.Path] = current
					}
				}
				if ack.Err != nil {
					slog.Warn("worker library watch submission failed", "error", ack.Err)
				}
				if e := persist(); e != nil {
					fail(e)
				}
				arm()
			case <-recovery.C:
				for _, root := range roots {
					if _, ok := registered[root]; !ok {
						if e := enroll(root, map[string]bool{}); e != nil && !workerLibraryWatchMissing(e) {
							slog.Warn("worker library watch recovery failed", "root", root, "error", e)
						}
					}
				}
				if e := persist(); e != nil {
					fail(e)
				}
			}
		}
	}()
	return watch, nil
}

// workerLibraryWatchContract 由编译器核对普通与目录工厂边界，不能误接成处理已生成任务的业务mock。
var _ ports.WorkerLibraryWatchFactory = WorkerLibraryWatchFiles{}
