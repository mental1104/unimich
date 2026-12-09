package storage

import (
	"context"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
)

// StatWorkerMetadataFile 对已由资产快照选定的path执行原跟随链接stat，保留目录/文件大小语义；不写原片。
func (s *MediaFiles) StatWorkerMetadataFile(ctx context.Context, path string) (ports.WorkerMetadataFileStat, error) {
	if e := ctx.Err(); e != nil {
		return ports.WorkerMetadataFileStat{}, e
	}
	info, e := os.Stat(path)
	if e != nil {
		return ports.WorkerMetadataFileStat{}, e
	}
	return ports.WorkerMetadataFileStat{Size: info.Size(), ModifiedAt: info.ModTime(), BirthTime: workerMetadataBirthTime(path)}, ctx.Err()
}

// RestoreWorkerMetadataOriginal 在ctx下复用已验证的手机原片恢复与媒体根/登记检查；cleanup只回收本次私有临时文件。
func (s *MediaFiles) RestoreWorkerMetadataOriginal(ctx context.Context, path string, recipe []byte) (string, func() error, error) {
	image, e := s.materializeBackupImage(ctx, path, recipe)
	if e != nil {
		return "", nil, e
	}
	return image.path, image.cleanup, nil
}
