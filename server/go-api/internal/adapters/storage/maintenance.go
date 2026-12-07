package storage

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"os"
	"strconv"
	"time"
)

// DetectInstall 随 ctx 探测原六目录；只打开根内已有 .immich，以无截断 r+ 写入毫秒时间戳，保持原检测副作用。
func (s *MediaFiles) DetectInstall(ctx context.Context) ([]domain.InstallFolder, error) {
	out := make([]domain.InstallFolder, 0, 6)
	for _, name := range []string{"encoded-video", "library", "upload", "profile", "thumbs", "backups"} {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		root, e := s.root.OpenRoot(name)
		if e != nil {
			return nil, e
		}
		dir, e := root.Open(".")
		if e != nil {
			root.Close()
			return nil, e
		}
		names, e := dir.Readdirnames(-1)
		dir.Close()
		if e != nil {
			root.Close()
			return nil, e
		}
		result := domain.InstallFolder{Folder: name}
		for _, entry := range names {
			if entry != ".immich" {
				result.Files++
			}
		}
		// 与源一致，读取失败时不尝试写入，写入失败只标 writable=false。
		if file, err := root.Open(".immich"); err == nil {
			_, err = io.Copy(io.Discard, file)
			result.Readable = err == nil
			file.Close()
			if result.Readable {
				if writable, err := root.OpenFile(".immich", os.O_WRONLY, 0); err == nil {
					_, err = writable.Write([]byte(strconv.FormatInt(time.Now().UnixMilli(), 10)))
					closeErr := writable.Close()
					result.Writable = err == nil && closeErr == nil
				}
			}
		}
		root.Close()
		out = append(out, result)
	}
	return out, nil
}
