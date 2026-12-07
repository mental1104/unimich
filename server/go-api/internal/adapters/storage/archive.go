package storage

import (
	"archive/zip"
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"io"
	"os"
)

// Archive 将 entries 交给当前适配器的受根目录约束读取器，在 ctx 生命周期内流式生成 ZIP Store。
// 返回流必须由调用者关闭；关闭会解除管道阻塞，不把整个原片或 ZIP 放进内存。
func (s *MediaFiles) Archive(ctx context.Context, entries []domain.ArchiveEntry) (io.ReadCloser, error) {
	// 原实现先恢复全部引用，再返回ZIP；配方损坏必须在HTTP提交响应头前报错。
	restored := map[int]*recoveredImage{}
	cleanup := func() {
		for _, image := range restored {
			_ = image.cleanup()
		}
	}
	for i, entry := range entries {
		if entry.BackupMetadata != nil {
			image, err := s.materializeBackupImage(ctx, entry.Path, entry.BackupMetadata)
			if err != nil {
				cleanup()
				return nil, err
			}
			restored[i] = image
		}
	}
	reader, writer := io.Pipe()
	go func() {
		defer cleanup()
		archive := zip.NewWriter(writer)
		e := s.writeArchive(ctx, archive, entries, restored)
		if e == nil {
			e = archive.Close()
		}
		_ = writer.CloseWithError(e)
	}()
	return reader, nil
}

// writeArchive 在 ctx 下逐个打开 entries，只在当前文件发送期间占用句柄，错误不会混入 ZIP 的正文。
func (s *MediaFiles) writeArchive(ctx context.Context, archive *zip.Writer, entries []domain.ArchiveEntry, restored map[int]*recoveredImage) error {
	for i, entry := range entries {
		if e := ctx.Err(); e != nil {
			return e
		}
		var file io.ReadSeekCloser
		var stat domain.MediaFileStat
		var e error
		if image := restored[i]; image != nil {
			var opened *os.File
			opened, e = os.Open(image.path)
			if e == nil {
				file = opened
				var info os.FileInfo
				info, e = opened.Stat()
				if e == nil {
					stat = domain.MediaFileStat{Size: info.Size(), ModifiedAt: info.ModTime()}
				} else {
					_ = opened.Close()
				}
			}
		} else {
			file, stat, e = s.OpenMedia(ctx, entry.Path)
		}
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return e
		}
		header := &zip.FileHeader{Name: entry.Name, Method: zip.Store}
		header.SetMode(0644)
		header.SetModTime(stat.ModifiedAt)
		target, e := archive.CreateHeader(header)
		if e == nil {
			_, e = io.Copy(target, file)
		}
		closeErr := file.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

var _ ports.ArchiveFiles = (*MediaFiles)(nil)
