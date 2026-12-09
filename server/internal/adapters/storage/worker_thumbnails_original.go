package storage

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"io"
	"os"
)

// RecoverWorkerThumbnailOriginal 借用已有受路径保护的恢复实现；只交出本任务临时文件和其专属回收函数。
func (s *MediaFiles) RecoverWorkerThumbnailOriginal(ctx context.Context, path string, recipe []byte) (string, func() error, error) {
	image, err := s.materializeBackupImage(ctx, path, recipe)
	if err != nil {
		return "", nil, err
	}
	return image.path, image.cleanup, nil
}

// CopyWorkerThumbnailFile 在ctx下覆盖写内嵌原始JPEG，关闭双方句柄，保留ExifTool随后修改的原流程。
func (s *MediaFiles) CopyWorkerThumbnailFile(ctx context.Context, source, target string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0666)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, input)
	return errors.Join(copyErr, output.Close(), ctx.Err())
}

var _ ports.WorkerThumbnailOriginalFiles = (*MediaFiles)(nil)
