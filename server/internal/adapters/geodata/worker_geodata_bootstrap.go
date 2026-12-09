package geodata

import (
	"bufio"
	"context"
	"iter"
	"os"
	"path/filepath"
)

// WorkerBootstrapFiles 只读取build/geodata中的公开固定资源，路径由调用方固定文件名提供。
type WorkerBootstrapFiles struct{ root string }

// NewWorkerBootstrapFiles 绑定原IMMICH_BUILD_DATA根，不扫描目录或下载资源。
func NewWorkerBootstrapFiles(build string) *WorkerBootstrapFiles {
	return &WorkerBootstrapFiles{filepath.Join(build, "geodata")}
}

// ReadWorkerGeodataResource 在ctx下读取固定资源；缺文件错误不伪装为空目录。
func (s *WorkerBootstrapFiles) ReadWorkerGeodataResource(ctx context.Context, name string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(s.root, name))
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return data, nil
}

// WorkerGeodataResourceLines 复现readline的LF/CRLF分割，每行检查取消，提前退出也关闭文件。
func (s *WorkerBootstrapFiles) WorkerGeodataResourceLines(ctx context.Context, name string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		file, err := os.Open(filepath.Join(s.root, name))
		if err != nil {
			yield("", err)
			return
		}
		defer file.Close()
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for scanner.Scan() {
			if err = ctx.Err(); err != nil {
				yield("", err)
				return
			}
			if !yield(scanner.Text(), nil) {
				return
			}
		}
		if err = scanner.Err(); err != nil {
			yield("", err)
		}
	}
}
