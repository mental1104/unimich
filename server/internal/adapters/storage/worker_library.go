package storage

import (
	"context"
	"crypto/sha1"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"io"
	"iter"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// WorkerLibraryFiles 借用媒体根校验和纯规则匹配器；外部发现只读打开，不拥有媒体根句柄，也不提供原片写入/删除。
type WorkerLibraryFiles struct {
	*MediaFiles
	matcher ports.WorkerLibraryMatcher
}

// NewWorkerLibraryFiles 借用media/matcher，构造不扫描文件；调用方在任务全部退出后关闭借用media。
func NewWorkerLibraryFiles(media *MediaFiles, matcher ports.WorkerLibraryMatcher) *WorkerLibraryFiles {
	return &WorkerLibraryFiles{media, matcher}
}

// workerLibraryRead 执行ctx下的只读系统调用；timed=true保留原readLibraryPath的30秒上限。
// 系统stat本身不可取消，迟到结果只进缓冲channel，不触发任何写操作；未计时的普通stat仍受角色取消控制。
func workerLibraryRead[T any](ctx context.Context, timed bool, read func() (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	current := ctx
	cancel := func() {}
	if timed {
		current, cancel = context.WithTimeout(ctx, 30*time.Second)
	}
	defer cancel()
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() { value, err := read(); done <- result{value, err} }()
	select {
	case value := <-done:
		return value.value, value.err
	case <-current.Done():
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		return zero, errors.New("Library file state read timed out")
	}
}

// StatWorkerLibrary 根据follow选择stat/lstat，timed对应原30秒包装；返回真实大小/时间/类型，不把错误改为缺失。
func (s *WorkerLibraryFiles) StatWorkerLibrary(ctx context.Context, path string, follow, timed bool) (ports.WorkerLibraryStat, error) {
	info, err := workerLibraryRead(ctx, timed, func() (os.FileInfo, error) {
		if follow {
			return os.Stat(path)
		}
		return os.Lstat(path)
	})
	if err != nil {
		return ports.WorkerLibraryStat{}, err
	}
	modified := info.ModTime()
	milliseconds := float64(modified.Unix())*1000 + float64(modified.Nanosecond())/1e6
	var signature string
	if !follow && info.Mode().IsRegular() {
		signature, _ = backupSignature(info)
	}
	return ports.WorkerLibraryStat{Signature: signature, Size: info.Size(), MtimeMS: milliseconds, DateMS: math.Trunc(milliseconds), IsDirectory: info.IsDir(), IsFile: info.Mode().IsRegular(), IsSymbolicLink: info.Mode()&os.ModeSymlink != 0}, nil
}

// RealWorkerLibraryPath 在ctx/原30秒上限下返回真实绝对路径，供目录增量拒绝任何路径祖先的符号链接。
func (s *WorkerLibraryFiles) RealWorkerLibraryPath(ctx context.Context, path string) (string, error) {
	return workerLibraryRead(ctx, true, func() (string, error) { return filepath.EvalSymlinks(path) })
}

// workerLibraryReader 每次实际Read前检查ctx，借用源流；关闭由HashWorkerLibrary持有者负责。
type workerLibraryReader struct {
	ctx    context.Context
	source io.Reader
}

// Read 将buffer交给原片只读流，取消不返回伪造的完整摘要。
func (r workerLibraryReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(buffer)
}

// HashWorkerLibrary 在ctx下计算真实内容SHA1，关闭文件；错误不返回部分摘要，原片永远只读。
func (s *WorkerLibraryFiles) HashWorkerLibrary(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	source, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	hash := sha1.New()
	_, readErr := io.Copy(hash, workerLibraryReader{ctx, source})
	err = errors.Join(readErr, source.Close(), ctx.Err())
	if err != nil {
		return nil, err
	}
	return hash.Sum(nil), nil
}

// WalkWorkerLibrary 在ctx下按原文件扩展/隐藏/排除/不跟随子链接规则流式读取roots，take为实际10000或目录128。
// 根本身可为原验证允许的目录别名；按输入路径去重结果，不对真实路径去重而合并两个不同外部身份。
func (s *WorkerLibraryFiles) WalkWorkerLibrary(ctx context.Context, roots, exclusions []string, take int) iter.Seq2[[]string, error] {
	return func(yield func([]string, error) bool) {
		if take <= 0 {
			yield(nil, errors.New("invalid library walk batch size"))
			return
		}
		batch := make([]string, 0, take)
		directories := append([]string{}, roots...)
		seenDirectories := map[string]bool{}
		seenFiles := map[string]bool{}
		for len(directories) > 0 {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			directory := directories[0]
			directories = directories[1:]
			if seenDirectories[directory] {
				continue
			}
			seenDirectories[directory] = true
			file, err := os.Open(directory)
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				continue
			}
			if err != nil {
				yield(nil, err)
				return
			}
			entries, readErr := file.ReadDir(-1)
			closeErr := file.Close()
			if errors.Is(readErr, syscall.ENOTDIR) {
				continue
			}
			if err = errors.Join(readErr, closeErr); err != nil {
				yield(nil, err)
				return
			}
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".") || entry.Type()&os.ModeSymlink != 0 {
					continue
				}
				path := filepath.Join(directory, entry.Name())
				excluded, matchErr := s.matcher.MatchWorkerLibrary(ctx, path, exclusions, false)
				if matchErr != nil {
					yield(nil, matchErr)
					return
				}
				if excluded {
					continue
				}
				if entry.IsDir() {
					excluded, matchErr = s.matcher.MatchWorkerLibrary(ctx, path+"/", exclusions, false)
					if matchErr != nil {
						yield(nil, matchErr)
						return
					}
					if !excluded {
						directories = append(directories, path)
					}
					continue
				}
				if !entry.Type().IsRegular() || domain.MediaType(filepath.Ext(entry.Name())) == "" {
					continue
				}
				absolute, absErr := filepath.Abs(path)
				if absErr != nil {
					yield(nil, absErr)
					return
				}
				if seenFiles[absolute] {
					continue
				}
				seenFiles[absolute] = true
				batch = append(batch, absolute)
				if len(batch) == take {
					if !yield(batch, nil) {
						return
					}
					batch = make([]string, 0, take)
				}
			}
		}
		if len(batch) > 0 {
			yield(batch, nil)
		}
	}
}

var _ ports.WorkerLibraryFiles = (*WorkerLibraryFiles)(nil)
