package photoedit

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
)

// RenderCrop 仅借用已经通过媒体读取权限校验的文件句柄。不能从请求指定路径。
func (s *Files) RenderCrop(ctx context.Context, stream io.ReadSeekCloser, args []string) ([]byte, error) {
	input, _ := stream.(*os.File)
	if native, ok := stream.(interface{ NativeFile() *os.File }); ok {
		input = native.NativeFile()
	}
	if input == nil {
		return nil, errors.New("original file unavailable")
	}
	file, e := os.CreateTemp("", "reframe-*.jpg")
	if e != nil {
		return nil, e
	}
	defer os.Remove(file.Name())
	defer file.Close()
	cmd := exec.CommandContext(ctx, "/usr/local/bin/unimich-reframe", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LD_LIBRARY_PATH=/usr/local/lib/unimich-photo-edit:/usr/local/lib:/lib/x86_64-linux-gnu:/usr/lib/x86_64-linux-gnu", "VIPS_CONCURRENCY=1", "LANG=C.UTF-8", "MAGICK_CONFIGURE_PATH=/etc/ImageMagick"}
	cmd.ExtraFiles = []*os.File{input, file}
	if e = cmd.Run(); e != nil {
		return nil, e
	}
	// 排除旧方向、缩略图和已失效的位置框。来源未包含拍摄标签时也写入标准方向。
	copyTags := exec.CommandContext(ctx, "/usr/bin/perl", "/usr/local/lib/unimich-exiftool/exiftool", "-overwrite_original", "-TagsFromFile", "/proc/self/fd/3", "-Make", "-Model", "-LensModel", "-LensMake", "-ISO", "-FNumber", "-ExposureTime", "-FocalLength", "-FocalLengthIn35mmFormat", "-DateTimeOriginal", "-SubSecTimeOriginal", "-OffsetTimeOriginal", "-CreateDate", "-GPS:all", "-Orientation#=1", file.Name())
	copyTags.ExtraFiles = []*os.File{input}
	copyTags.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	if e = copyTags.Run(); e != nil {
		return nil, e
	}
	info, e := os.Stat(file.Name())
	if e != nil || info.Size() > 128<<20 || info.Size() == 0 {
		return nil, errors.New("invalid crop size")
	}
	return os.ReadFile(file.Name())
}
