package photoedit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// withinDirectory 返回candidate是否等于root或在其子树；只比较规范路径，不读取文件或使用字符串前缀猜测。
func withinDirectory(root, candidate string) bool {
	relative, e := filepath.Rel(root, candidate)
	return e == nil && (relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)))
}

// ValidateRoot 在ctx下保留原目录检查顺序；protected由应用读取媒体根与所有有效外部库，不得仅包含当前用户的库。
// 缺失保护路径按绝对路径判断，存在路径解析符号链接，双向重叠均拒绝；不创建或修复管理员目录。
func (s *Files) ValidateRoot(ctx context.Context, protected []string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if !filepath.IsAbs(s.Root) {
		return &domain.Fault{Kind: domain.Unavailable, Message: "Configure an absolute IMMICH_PHOTO_EDIT_DIR"}
	}
	root, e := filepath.EvalSymlinks(s.Root)
	if e != nil {
		return &domain.Fault{Kind: domain.Unavailable, Message: "Photo edit storage directory is unavailable"}
	}
	info, e := os.Stat(root)
	if e != nil || !info.IsDir() {
		return &domain.Fault{Kind: domain.Unavailable, Message: "Photo edit storage directory is unavailable"}
	}
	for _, input := range protected {
		if e = ctx.Err(); e != nil {
			return e
		}
		resolved, pathError := filepath.EvalSymlinks(input)
		if pathError != nil {
			resolved, pathError = filepath.Abs(input)
		}
		if pathError != nil {
			return pathError
		}
		if withinDirectory(resolved, root) || withinDirectory(root, resolved) {
			return &domain.Fault{Kind: domain.Unavailable, Message: "Photo edit storage must be separate from Immich media and import paths"}
		}
	}
	return ctx.Err()
}

// SaveUpload 在ctx下写入ownerID/id的真实上传字节与固定preview.jpg；extension只接受原解码格式映射。
// 只回收本次新建版本目录，UUID碰撞时保留已有文件；目录句柄限制后续子路径不能逃出工作台。
func (s *Files) SaveUpload(ctx context.Context, ownerID, id, extension string, input []byte) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if extension != "jpg" && extension != "png" && extension != "webp" && extension != "tiff" && extension != "heic" {
		return errors.New("invalid photo edit image extension")
	}
	if _, e := s.path(ownerID, id, "image."+extension); e != nil {
		return e
	}
	root, e := os.OpenRoot(s.Root)
	if e != nil {
		return e
	}
	defer root.Close()
	if e = root.MkdirAll(ownerID, 0700); e != nil {
		return e
	}
	directory := filepath.Join(ownerID, id)
	// 上传版本ID由服务端新生成；独占创建避免失败清理误删已经存在的历史版本。
	if e = root.Mkdir(directory, 0700); e != nil {
		return e
	}
	keep := false
	defer func() {
		if !keep {
			_ = root.RemoveAll(directory)
		}
	}()
	file, e := temporaryImage(ctx, input)
	if e != nil {
		return e
	}
	defer func() { _ = file.Close(); _ = os.Remove(file.Name()) }()
	preview, e := root.OpenFile(filepath.Join(directory, "preview.jpg"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0666)
	if e != nil {
		return e
	}
	_, processError := runImage(ctx, imageProcessInput{operation: imagePreview, input: file, output: preview})
	closeError := preview.Close()
	if processError != nil {
		return processError
	}
	if closeError != nil {
		return closeError
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	image, e := root.OpenFile(filepath.Join(directory, "image."+extension), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, writeError := image.Write(input)
	closeError = image.Close()
	if writeError != nil {
		return writeError
	}
	if closeError != nil {
		return closeError
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	keep = true
	return nil
}

var _ ports.PhotoEditWorkspace = (*Files)(nil)
