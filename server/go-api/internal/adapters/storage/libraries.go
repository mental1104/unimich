package storage

import (
	"context"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ValidateLibraryPath 在 ctx 下按原解析顺序验证 path：先拒绝媒体根，再绝对路径、stat 和 R_OK；不解析符号链接。
func (s *MediaFiles) ValidateLibraryPath(ctx context.Context, path string) (domain.LibraryPathValidation, error) {
	result := domain.LibraryPathValidation{Path: path}
	if e := ctx.Err(); e != nil {
		return result, e
	}
	resolved, e := filepath.Abs(path)
	if e != nil {
		return result, e
	}
	if strings.HasPrefix(resolved+"/", strings.TrimSuffix(s.location, "/")+"/") {
		result.Message = "Cannot use media upload folder for external libraries"
		return result, nil
	}
	if !filepath.IsAbs(path) {
		result.Message = "Import path must be absolute, try " + resolved
		return result, nil
	}
	stat, e := os.Stat(path)
	if e != nil {
		switch {
		case errors.Is(e, os.ErrNotExist):
			result.Message = "Path does not exist (ENOENT)"
		case errors.Is(e, syscall.ENOTDIR):
			result.Message = fmt.Sprintf("Error: ENOTDIR: not a directory, stat '%s'", path)
		case errors.Is(e, os.ErrPermission):
			result.Message = fmt.Sprintf("Error: EACCES: permission denied, stat '%s'", path)
		default:
			result.Message = e.Error()
		}
		return result, nil
	}
	if !stat.IsDir() {
		result.Message = "Not a directory"
		return result, nil
	}
	if syscall.Access(path, 4) != nil {
		result.Message = "Lacking read permission for folder"
		return result, nil
	}
	result.Valid = true
	return result, nil
}
