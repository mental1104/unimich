package storage

import (
	"context"
	"crypto/sha1"
	"errors"
	"io"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/mental1104/immich/server/internal/domain"
)

// WorkerIntegrityFiles 实现原完整性检查的直接文件操作，不接受HTTP用户路径、不保存文件或库状态。
type WorkerIntegrityFiles struct{}

// StatWorkerIntegrity 在ctx取消前执行原跟随链接的stat；目录也成功，错误留给调用方原缺失/刷新规则处理。
func (WorkerIntegrityFiles) StatWorkerIntegrity(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := os.Stat(path)
	return err
}

// workerIntegrityReader 在每次读取前检查ctx，不拥有或关闭底层文件，允许返回中断前已经读到的部分hash。
type workerIntegrityReader struct {
	ctx    context.Context
	reader io.Reader
}

// Read 将buffer交给实际文件流；ctx取消返回取消错误，调用方保留已处理字节，不伪造完整读取。
func (r workerIntegrityReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}

// HashWorkerIntegrity 在ctx下读取path真实SHA1，任何失败仍返回已读取部分的digest，供原refresh的特殊比较分支。
// 文件仅只读打开；Linux目录读取沿实际EISDIR失败，不提前转换为其他业务错误。
func (WorkerIntegrityFiles) HashWorkerIntegrity(ctx context.Context, path string) ([]byte, error) {
	hash := sha1.New()
	if err := ctx.Err(); err != nil {
		return hash.Sum(nil), err
	}
	file, err := os.Open(path)
	if err != nil {
		return hash.Sum(nil), err
	}
	_, err = io.Copy(hash, workerIntegrityReader{ctx, file})
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	return hash.Sum(nil), err
}

// UnlinkWorkerIntegrity 在ctx下只unlink指定无引用路径；不递归、不跟随链接目标，ENOENT仍交给原吞错分支。
func (WorkerIntegrityFiles) UnlinkWorkerIntegrity(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return syscall.Unlink(path)
}

// WalkWorkerIntegrity 在ctx下流式扫描roots的原支持image/video后缀，排除隐藏条目和子符号链接，按take分批。
// 原fast-glob未定义目录枚举完成顺序；这里保留原始目录读取次序、目录层级队列和输入根次序，不承诺跨目录瞬时顺序。
func (WorkerIntegrityFiles) WalkWorkerIntegrity(ctx context.Context, roots []string, take int) iter.Seq2[[]string, error] {
	return func(yield func([]string, error) bool) {
		if take <= 0 {
			yield(nil, errors.New("invalid integrity walk batch size"))
			return
		}
		batch := make([]string, 0, take)
		directories := append([]string{}, roots...)
		for len(directories) > 0 {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			directory := directories[0]
			directories = directories[1:]
			file, err := os.Open(directory)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				yield(nil, err)
				return
			}
			entries, readErr := file.ReadDir(-1)
			closeErr := file.Close()
			if readErr != nil {
				if errors.Is(readErr, syscall.ENOTDIR) {
					continue
				}
				yield(nil, readErr)
				return
			}
			if closeErr != nil {
				yield(nil, closeErr)
				return
			}
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".") || entry.Type()&os.ModeSymlink != 0 {
					continue
				}
				path := filepath.Join(directory, entry.Name())
				if entry.IsDir() {
					directories = append(directories, path)
					continue
				}
				if !entry.Type().IsRegular() || domain.MediaType(filepath.Ext(entry.Name())) == "" {
					continue
				}
				absolute, err := filepath.Abs(path)
				if err != nil {
					yield(nil, err)
					return
				}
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
