package photoedit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// SavePreview 在ctx下只读打开已授权source，保存ownerID/id的两个固定预览名之一；只写独立工作台。
// 失败保留历史与原片，调用方负责版本failed状态；source不能来自未授权HTTP路径参数。
func (s *Files) SavePreview(ctx context.Context, ownerID, id, name, source string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if name != "original-input.jpg" && name != "preview.jpg" {
		return errors.New("invalid photo edit preview name")
	}
	if _, e := s.path(ownerID, id, name); e != nil {
		return e
	}
	input, e := os.Open(source)
	if e != nil {
		return e
	}
	defer input.Close()
	info, e := input.Stat()
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() {
		return errors.New("invalid photo edit input file")
	}
	root, e := os.OpenRoot(s.Root)
	if e != nil {
		return e
	}
	defer root.Close()
	directory := filepath.Join(ownerID, id)
	if e = root.MkdirAll(directory, 0700); e != nil {
		return e
	}
	output, e := root.OpenFile(filepath.Join(directory, name), os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0666)
	if e != nil {
		return e
	}
	_, processError := runImage(ctx, imageProcessInput{operation: imagePreview, input: input, output: output})
	closeError := output.Close()
	if processError != nil {
		return processError
	}
	return closeError
}

// ImagePath 在ctx下只接受三个固定JPEG文件并确认普通文件；路径仅在当前后台任务内部传给模型。
func (s *Files) ImagePath(ctx context.Context, ownerID, id, name string) (string, error) {
	if e := ctx.Err(); e != nil {
		return "", e
	}
	if name != "original-input.jpg" && name != "preview.jpg" && name != "image.jpg" {
		return "", errors.New("invalid photo edit input name")
	}
	target, e := s.path(ownerID, id, name)
	if e != nil {
		return "", e
	}
	root, e := os.OpenRoot(s.Root)
	if e != nil {
		return "", e
	}
	defer root.Close()
	info, e := root.Stat(filepath.Join(ownerID, id, name))
	if e != nil {
		return "", e
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("invalid photo edit input file")
	}
	return target, nil
}
