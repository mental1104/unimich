package storage

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"path/filepath"
)

// WorkerHLSDirectories 删除数据库指定会话目录，复用原 Unix rm 兼容层；与面向 API 的只读 HLSFiles 分开。
type WorkerHLSDirectories struct {
	location, tempDir string
	removal           *workerDirectoryRemoval
}

// NewWorkerHLSDirectories 记录媒体根 location 和原 IMMICH_HLS_TEMP_DIR；路径计算推迟至实际有会话时。
func NewWorkerHLSDirectories(location, tempDir string) *WorkerHLSDirectories {
	return &WorkerHLSDirectories{location, tempDir, newWorkerDirectoryRemoval()}
}

// RemoveWorkerHLSSessionDirectory 在 ctx 下删除 session 的散列缓存目录；没有原片或长期视频目录扫描。
// tempDir 相对路径保留原错误文本，空配置沿用 encoded-video，ENOENT 沿用原忽略语义。
func (s *WorkerHLSDirectories) RemoveWorkerHLSSessionDirectory(ctx context.Context, session ports.WorkerExpiredHLSSession) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	base := filepath.Join(s.location, "encoded-video")
	if s.tempDir != "" {
		if !filepath.IsAbs(s.tempDir) {
			return errors.New("IMMICH_HLS_TEMP_DIR must be an absolute path")
		}
		base = s.tempDir
	}
	// id 和 owner 来自 UUID 数据库列；守卫防止错误的内部调用切片越界，不接受自由路径。
	if len(session.ID) != 36 || len(session.OwnerID) != 36 {
		return errors.New("invalid worker HLS session identity")
	}
	path := filepath.Join(base, session.OwnerID, session.ID[:2], session.ID[2:4], session.ID)
	if _, err := s.removal.lstat(ctx, path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return workerDirectoryFailure("lstat", path, err)
	}
	return s.removal.remove(ctx, path)
}

// HLSDirectory 与 API 打开文件使用相同的受限相对路径。
func (s *WorkerHLSDirectories) HLSDirectory(owner, id string, variant int) (string, error) {
	base := s.tempDir
	if base == "" {
		base = filepath.Join(s.location, "encoded-video")
	}
	if !filepath.IsAbs(base) {
		return "", errors.New("invalid HLS root")
	}
	path, err := (&HLSFiles{}).relativeHLS(owner, id, variant, "init.mp4")
	if err != nil {
		return "", err
	}
	return filepath.Dir(filepath.Join(base, path)), nil
}
