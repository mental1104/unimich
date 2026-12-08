package photoedit

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// Original 从应用已重新授权的资产选择模型输入；Reader限制媒体读取，Home只容纳本功能转换文件。
// ExifTool为空时使用镜像固定路径；NEF只提内嵌预览，不执行完整RAW显影。
type Original struct {
	Assets         ports.AssetReadStore
	Reader         ports.MediaReader
	Home, ExifTool string
}

// regularPath 在ctx下沿用媒体端口的可读边界和实际文件大小；返回已关闭流的既有path，不拥有原文件。
func (s *Original) regularPath(ctx context.Context, path string) bool {
	stream, info, e := s.Reader.OpenMedia(ctx, path)
	if e != nil {
		return false
	}
	_ = stream.Close()
	return info.Size <= 20*1024*1024
}

// PhotoEditOriginal 在ctx下选择asset的原图、HEIC/NEF转换或未编辑预览；actor只代表已完成逐资产授权的任务身份。
// 成功返回release只回收当前临时图像；直接原图/预览的release为空操作，绝不删除图库文件。
func (s *Original) PhotoEditOriginal(ctx context.Context, actor domain.Actor, asset domain.AssetDetail) (string, string, func(), error) {
	if e := ctx.Err(); e != nil {
		return "", "", nil, e
	}
	extension := strings.ToLower(filepath.Ext(asset.OriginalName))
	switch extension {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif":
		stream, info, err := s.Reader.OpenMedia(ctx, asset.OriginalPath)
		if err == nil {
			var native *os.File
			if file, ok := stream.(*os.File); ok {
				native = file
			} else if file, ok := stream.(interface{ NativeFile() *os.File }); ok {
				native = file.NativeFile()
			}
			if native != nil && info.Size <= 20*1024*1024 {
				return "original", native.Name(), func() { _ = stream.Close() }, nil
			}
			_ = stream.Close()
		}
	}
	if extension == ".nef" || extension == ".heic" || extension == ".heif" {
		converted, e := s.convert(ctx, asset.OriginalPath, extension == ".nef")
		if e == nil {
			source := "converted"
			if extension == ".nef" {
				source = "embedded-preview"
			}
			return source, converted, func() { _ = os.Remove(converted) }, nil
		}
		// 与原服务一致，转换/内嵌提取失败只回退非编辑预览，不能把完整RAW当作模型图片。
	}
	preview, e := s.Assets.AssetFile(ctx, asset.ID, "preview", false)
	if e != nil && !errors.Is(e, ports.ErrNotFound) {
		return "", "", nil, e
	}
	if e == nil && preview.Path != nil && s.regularPath(ctx, *preview.Path) {
		return "preview", *preview.Path, func() {}, nil
	}
	if e = ctx.Err(); e != nil {
		return "", "", nil, e
	}
	return "unavailable", "", nil, errors.New("No readable original image or preview")
}

// embedded 在ctx下依次尝试原四种ExifTool二进制标签；stdout直接写自有临时文件，避免大RAW预览驻留Go堆。
// input只借用至子进程退出；返回文件由调用者关闭并删除，不继承数据库或模型认证环境。
func (s *Original) embedded(ctx context.Context, input *os.File) (*os.File, error) {
	for _, tag := range []string{"JpgFromRaw2", "JpgFromRaw", "PreviewJXL", "PreviewImage"} {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		output, e := os.CreateTemp("", "unimich-photo-embedded-*")
		if e != nil {
			return nil, e
		}
		arguments := []string{"-b", "-" + tag, "/proc/self/fd/3"}
		executable := s.ExifTool
		if executable == "" {
			executable = "/usr/bin/perl"
			arguments = append([]string{"/usr/local/lib/unimich-exiftool/exiftool"}, arguments...)
		}
		command := exec.CommandContext(ctx, executable, arguments...)
		command.ExtraFiles = []*os.File{input}
		command.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
		command.Stdout = output
		var diagnostics imageProcessOutput
		command.Stderr = &diagnostics
		e = command.Run()
		info, statError := output.Stat()
		if e == nil && statError == nil && info.Size() > 0 {
			if _, e = output.Seek(0, io.SeekStart); e == nil {
				return output, nil
			}
		}
		_ = output.Close()
		_ = os.Remove(output.Name())
	}
	return nil, errors.New("No embedded preview")
}

// convert 在ctx下只读打开已登记媒体，转为原4096/Q90 JPEG；专用workspace不存在时保持原回退顺序。
// 不主动创建HOME或读取个人登录；失败清理仅限本次临时输入/输出，保留原片。
func (s *Original) convert(ctx context.Context, path string, nef bool) (string, error) {
	if !filepath.IsAbs(s.Home) {
		return "", errors.New("invalid photo model home")
	}
	stream, _, e := s.Reader.OpenMedia(ctx, path)
	if e != nil {
		return "", e
	}
	defer stream.Close()
	input, ok := stream.(*os.File)
	if !ok {
		if native, available := stream.(interface{ NativeFile() *os.File }); available {
			input, ok = native.NativeFile(), true
		}
	}
	if !ok {
		return "", errors.New("native photo input unavailable")
	}
	if nef {
		input, e = s.embedded(ctx, input)
		if e != nil {
			return "", e
		}
		defer func() { _ = input.Close(); _ = os.Remove(input.Name()) }()
	}
	target := filepath.Join(s.Home, "workspace", domain.NewFutoUUID()+".jpg")
	output, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		return "", e
	}
	_, processError := runImage(ctx, imageProcessInput{operation: imageModelInput, input: input, output: output})
	closeError := output.Close()
	if processError != nil || closeError != nil {
		_ = os.Remove(target)
		if processError != nil {
			return "", processError
		}
		return "", closeError
	}
	return target, nil
}

var _ ports.PhotoEditOriginal = (*Original)(nil)
