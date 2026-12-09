package metadata

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/ports"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// workerMetadataExifArguments 由冻结ReadTask.for导出的纯参数，包括原UTF-8修复Filter；不包含自有TS业务或运行时Node。
//
//go:embed worker_metadata_exif_args.json
var workerMetadataExifArguments []byte

// WorkerMetadataExif 是原ExifTool只读CLI适配；每次一进程，日期/GPS/时区归一化由后续专门解析器处理。
// binary必须由部署工具层提供，本对象不安装工具、不持有原片、不创建后台轮询；性能尚未验收。
type WorkerMetadataExif struct {
	binary               string
	imageArgs, videoArgs []string
	concurrency          ports.WorkerExifConcurrency
}

// NewWorkerMetadataExif 借用绝对binary路径及至多一个角色共享配额并加载冻结参数；构造不启动进程。
// 未传concurrency沿独立适配器语义；完整角色必须传共享配额，不能分别限制读写池。
func NewWorkerMetadataExif(binary string, concurrency ...ports.WorkerExifConcurrency) (*WorkerMetadataExif, error) {
	if len(concurrency) > 1 {
		return nil, errors.New("multiple worker ExifTool concurrency controllers")
	}
	if !filepath.IsAbs(binary) {
		return nil, errors.New("absolute ExifTool binary required")
	}
	var source struct {
		Reads          struct{ Image, Video []string }
		ExtraArguments []string
	}
	if err := json.Unmarshal(workerMetadataExifArguments, &source); err != nil {
		return nil, err
	}
	image, video := append([]string{}, source.Reads.Image...), append([]string{}, source.Reads.Video...)
	image = append(image, source.ExtraArguments...)
	video = append(video, source.ExtraArguments...)
	result := &WorkerMetadataExif{binary: binary, imageArgs: image, videoArgs: video}
	if len(concurrency) == 1 {
		result.concurrency = concurrency[0]
	}
	return result, nil
}

// WorkerMetadataReadArguments 返回path与videoExtension对应的原ReadTask CLI参数，控制字符沿原防注入规则拒绝。
// 返回独立切片；只替换固定SourceFile槽位，不把原片内容或调用方参数作为选项执行。
func (s *WorkerMetadataExif) WorkerMetadataReadArguments(path string, videoExtension bool) ([]string, error) {
	if strings.ContainsAny(path, "\r\n\x00") {
		return nil, errors.New("invalid ExifTool source path")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	base := s.imageArgs
	if videoExtension {
		base = s.videoArgs
	}
	args := append([]string{}, base...)
	found := false
	for i, arg := range args {
		if arg == "/__UNIMICH_SOURCE_FILE__" {
			args[i] = absolute
			found = true
		}
	}
	if !found {
		return nil, errors.New("ExifTool source argument missing")
	}
	return args, nil
}

// ReadWorkerMetadataRaw 在ctx和原两分钟限时下执行冻结image/video参数；原始日期/结构/无效UTF-8信封保持JSON值不变。
// 有效JSON即返回原ExitCode与stderr供解析层决定错误/警告，不把warning-only非零退出自动丢弃；无有效JSON才返回工具错误。
func (s *WorkerMetadataExif) ReadWorkerMetadataRaw(ctx context.Context, path string, videoExtension bool) (ports.WorkerMetadataRawExif, error) {
	args, err := s.WorkerMetadataReadArguments(path, videoExtension)
	if err != nil {
		return ports.WorkerMetadataRawExif{}, err
	}
	if s.concurrency != nil {
		release, err := s.concurrency.Acquire(ctx)
		if err != nil {
			return ports.WorkerMetadataRawExif{}, err
		}
		defer release()
	}
	child, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(child, s.binary, args...)
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	command.Stdout = stdout
	command.Stderr = stderr
	commandErr := command.Run()
	if child.Err() != nil {
		return ports.WorkerMetadataRawExif{}, child.Err()
	}
	exitCode := 0
	if commandErr != nil {
		var exit *exec.ExitError
		if !errors.As(commandErr, &exit) {
			return ports.WorkerMetadataRawExif{}, commandErr
		}
		exitCode = exit.ExitCode()
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(stdout.Bytes(), &rows); err != nil || len(rows) != 1 {
		if commandErr != nil {
			return ports.WorkerMetadataRawExif{Stderr: stderr.String(), ExitCode: exitCode}, fmt.Errorf("ExifTool failed: %w: %s", commandErr, stderr.String())
		}
		return ports.WorkerMetadataRawExif{Stderr: stderr.String(), ExitCode: exitCode}, errors.New("invalid ExifTool read JSON")
	}
	return ports.WorkerMetadataRawExif{Tags: rows[0], Stderr: stderr.String(), ExitCode: exitCode}, nil
}

// ExtractWorkerMetadataBinary 在ctx下保留原BinaryToBufferTask的JSON/base64读取与大小写匹配，仅开放元数据主体实际使用的两个标签。
// 缺失标签返回原not found错误，不把空缓冲区当已提取视频；输出仅在内存中交给上层motion提取流程。
func (s *WorkerMetadataExif) ExtractWorkerMetadataBinary(ctx context.Context, path, tag string) ([]byte, error) {
	if tag != "MotionPhotoVideo" && tag != "EmbeddedVideoFile" {
		return nil, errors.New("unsupported metadata binary tag")
	}
	if strings.ContainsAny(path, "\r\n\x00") {
		return nil, errors.New("invalid ExifTool source path")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if s.concurrency != nil {
		release, err := s.concurrency.Acquire(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	child, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(child, s.binary, "-json", "-b", "-"+tag, absolute, "-ignoreMinorErrors", "-use", "MWG")
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	command.Stdout = stdout
	command.Stderr = stderr
	commandErr := command.Run()
	if child.Err() != nil {
		return nil, child.Err()
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(stdout.Bytes(), &rows); err == nil && len(rows) == 1 {
		for key, raw := range rows[0] {
			if strings.EqualFold(key, tag) {
				var value string
				if json.Unmarshal(raw, &value) == nil && strings.HasPrefix(value, "base64:") {
					return base64.StdEncoding.DecodeString(strings.TrimPrefix(value, "base64:"))
				}
			}
		}
	}
	if commandErr != nil {
		return nil, fmt.Errorf("ExifTool binary read failed: %w: %s", commandErr, stderr.String())
	}
	return nil, errors.New(tag + " not found")
}
