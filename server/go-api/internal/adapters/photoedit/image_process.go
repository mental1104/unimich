package photoedit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// imageProcessOutput 限制单次原生进程的stdout/stderr内存，各自最多64KiB；超量时仍消费输入，避免子进程阻塞。
type imageProcessOutput struct{ bytes.Buffer }

// Write 消费data并仅保留前64KiB；返回全部长度，不把子进程诊断当作HTTP正文。
func (b *imageProcessOutput) Write(data []byte) (int, error) {
	length := len(data)
	if remaining := 65536 - b.Len(); remaining > 0 {
		if len(data) > remaining {
			data = data[:remaining]
		}
		_, _ = b.Buffer.Write(data)
	}
	return length, nil
}

// imageOperation 是原生工具的固定操作，不接受用户提供的命令名。
type imageOperation string

const (
	imageInspect    imageOperation = "inspect"
	imagePreview    imageOperation = "preview"
	imageModelInput imageOperation = "model-input"
	imageHistogram  imageOperation = "histogram"
	imageRender     imageOperation = "render"
	imageAnnotation imageOperation = "annotation"
)

// imageProcessInput 借用一次子进程的输入/输出和可选SVG文件；options仅成片参数，不解释为shell命令。
type imageProcessInput struct {
	operation              imageOperation
	input, output, overlay *os.File
	options                []string
}

// runImage 在ctx下执行invocation固定操作；所有FD借用至进程结束后才可关闭。
// 返回固定JSON字节或内部错误，诊断不作为HTTP正文，不继承数据库、模型或会话秘密。
func runImage(ctx context.Context, invocation imageProcessInput) ([]byte, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if invocation.operation != imageInspect && invocation.operation != imagePreview && invocation.operation != imageModelInput && invocation.operation != imageHistogram && invocation.operation != imageRender && invocation.operation != imageAnnotation {
		return nil, fmt.Errorf("invalid photo edit image operation")
	}
	writes := invocation.operation == imagePreview || invocation.operation == imageModelInput || invocation.operation == imageRender || invocation.operation == imageAnnotation
	if invocation.input == nil || writes != (invocation.output != nil) || (invocation.operation == imageAnnotation) != (invocation.overlay != nil) || (invocation.operation != imageRender && len(invocation.options) != 0) {
		return nil, fmt.Errorf("invalid photo edit image files")
	}
	arguments := []string{string(invocation.operation), "/proc/self/fd/3"}
	files := []*os.File{invocation.input}
	if invocation.output != nil {
		arguments = append(arguments, "/proc/self/fd/4")
		files = append(files, invocation.output)
	}
	if invocation.overlay != nil {
		arguments = append(arguments, "/proc/self/fd/5")
		files = append(files, invocation.overlay)
	}
	arguments = append(arguments, invocation.options...)
	command := exec.CommandContext(ctx, "/usr/local/bin/unimich-photo-edit-image", arguments...)
	command.ExtraFiles = files
	// Magick模块描述和原策略一起打包；显式白名单防止借用API环境中的连接及个人模型配置。
	command.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8", "VIPS_CONCURRENCY=1",
		"LD_LIBRARY_PATH=/usr/local/lib/unimich-photo-edit:/usr/local/lib:/lib/x86_64-linux-gnu:/usr/lib/x86_64-linux-gnu",
		"FONTCONFIG_PATH=/etc/fonts", "MAGICK_CONFIGURE_PATH=/etc/ImageMagick"}
	var stdout, stderr imageProcessOutput
	command.Stdout, command.Stderr = &stdout, &stderr
	if e := command.Run(); e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("photo edit image operation failed: %w: %s", e, stderr.String())
	}
	return stdout.Bytes(), nil
}

// temporaryImage 在ctx下将input写入0600自有临时文件并定位到开头；返回文件归调用者关闭并按Name移除。
// 它不写工作台或图库，支持原FileInterceptor在内存中接收的有界完整上传字节。
func temporaryImage(ctx context.Context, input []byte) (*os.File, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	file, e := os.CreateTemp("", "unimich-photo-edit-input-*")
	if e != nil {
		return nil, e
	}
	keep := false
	defer func() {
		// 未转移给调用方时，失败路径同时关闭并回收暂存，不影响已有版本。
		if !keep {
			_ = file.Close()
			_ = os.Remove(file.Name())
		}
	}()
	if _, e = io.Copy(file, bytes.NewReader(input)); e != nil {
		return nil, e
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	if _, e = file.Seek(0, io.SeekStart); e != nil {
		return nil, e
	}
	keep = true
	return file, nil
}

// InspectImage 在ctx下通过真实原生解码器检查input；临时文件始终回收，不建立工作台版本。
func (s *Files) InspectImage(ctx context.Context, input []byte) (domain.PhotoEditImageInfo, error) {
	file, e := temporaryImage(ctx, input)
	if e != nil {
		return domain.PhotoEditImageInfo{}, e
	}
	defer func() { _ = file.Close(); _ = os.Remove(file.Name()) }()
	raw, e := runImage(ctx, imageProcessInput{operation: imageInspect, input: file})
	if e != nil {
		return domain.PhotoEditImageInfo{}, e
	}
	var info domain.PhotoEditImageInfo
	e = json.Unmarshal(raw, &info)
	return info, e
}

// Measure 在ctx下读取ownerID/id的应用固定name，经已打开FD统计，不把路径作为任意子进程参数。
func (s *Files) Measure(ctx context.Context, ownerID, id, name string) (domain.PhotoEditHistogram, error) {
	stream, _, e := s.File(ctx, ownerID, id, name)
	if e != nil {
		return domain.PhotoEditHistogram{}, e
	}
	defer stream.Close()
	file, ok := stream.(*os.File)
	if !ok {
		return domain.PhotoEditHistogram{}, fmt.Errorf("invalid photo edit image handle")
	}
	raw, e := runImage(ctx, imageProcessInput{operation: imageHistogram, input: file})
	if e != nil {
		return domain.PhotoEditHistogram{}, e
	}
	var result domain.PhotoEditHistogram
	e = json.Unmarshal(raw, &result)
	return result, e
}
