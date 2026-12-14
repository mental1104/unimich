package workerthumbnails

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/histogram"
	"github.com/mental1104/immich/server/internal/ports"
	"io"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Renderer 只借用固定原生工具路径，拥有各次调用的临时像素文件，不启动常驻进程或持有业务连接。
type Renderer struct{ binary, exiftool, temporary string }

// NewRenderer 验证绝对可执行binary/exiftool及临时目录；不访问媒体文件、不继承数据库/模型凭据。
func NewRenderer(binary, exiftool, temporary string) (*Renderer, error) {
	if !filepath.IsAbs(binary) || !filepath.IsAbs(exiftool) || !filepath.IsAbs(temporary) {
		return nil, errors.New("absolute worker image tool paths required")
	}
	for _, path := range []string{binary, exiftool} {
		if _, err := exec.LookPath(path); err != nil {
			return nil, err
		}
	}
	return &Renderer{binary, exiftool, temporary}, nil
}

// imageDiagnostics 限制原生stdout/stderr各64KiB；超限仍消费完整流，避免子进程阻塞。
type imageDiagnostics struct{ bytes.Buffer }

// Write 消费data但只保留诊断上限，返回原长度，不把私人路径复制到监控字段。
func (b *imageDiagnostics) Write(data []byte) (int, error) {
	n := len(data)
	if remaining := 65536 - b.Len(); remaining > 0 {
		if len(data) > remaining {
			data = data[:remaining]
		}
		_, _ = b.Buffer.Write(data)
	}
	return n, nil
}

// temporaryFile 创建本Renderer独占文件并立即关闭创建句柄；release重复安全且只删除此文件。
func (s *Renderer) temporaryFile() (string, func() error, error) {
	file, err := os.CreateTemp(s.temporary, "unimich-worker-thumbnails-*")
	if err != nil {
		return "", nil, err
	}
	path := file.Name()
	if err = file.Close(); err != nil {
		_ = os.Remove(path)
		return "", nil, err
	}
	var once sync.Once
	var result error
	release := func() error {
		once.Do(func() {
			result = os.Remove(path)
			if os.IsNotExist(result) {
				result = nil
			}
		})
		return result
	}
	return path, release, nil
}

// native 在ctx下执行固定图片操作，输入/输出只通过本次打开FD借用；返回固定JSON，不经过shell。
// inspect 和 histogram 仅输出 JSON，其他输出覆盖语义与原 Sharp 一致；取消等进程退出后关闭全部 FD。
func (s *Renderer) native(ctx context.Context, operation, input, output string, options ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	source, err := os.Open(input)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	files := []*os.File{source}
	// 可选的额外统计通过私有环境变量启用，旧工具忽略它，保持原解码命令与输出兼容。
	measure := operation == "decode-histogram"
	if measure {
		operation = "decode"
	}
	args := []string{"worker-thumbnails", operation, "/proc/self/fd/3"}
	if output != "" {
		target, err := os.OpenFile(output, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o666)
		if err != nil {
			return nil, err
		}
		defer target.Close()
		files = append(files, target)
		args = append(args, "/proc/self/fd/4")
	}
	args = append(args, options...)
	command := exec.CommandContext(ctx, s.binary, args...)
	command.ExtraFiles = files
	command.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8", "VIPS_CONCURRENCY=1", "LD_LIBRARY_PATH=/usr/local/lib:/lib/x86_64-linux-gnu:/usr/lib/x86_64-linux-gnu", "FONTCONFIG_PATH=/etc/fonts", "MAGICK_CONFIGURE_PATH=/etc/ImageMagick"}
	if measure {
		command.Env = append(command.Env, "UNIMICH_THUMBNAIL_HISTOGRAM=1")
	}
	var stdout, stderr imageDiagnostics
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err = command.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("worker image operation failed: %w: %s", err, stderr.String())
	}
	return stdout.Bytes(), nil
}

// boolOption 是原内部CLI的0/1协议，不改变配置布尔语义。
func boolOption(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

// imageNumber 保留JS数字序列化的零/有限小数，拒绝不能传给原生像素协议的NaN/Infinity。
func imageNumber(value float64) (string, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return "", errors.New("invalid worker image numeric parameter")
	}
	if value == 0 {
		return "0", nil
	}
	return strconv.FormatFloat(value, 'g', -1, 64), nil
}

// imageEditArguments 先取原第一个crop，再按transformation-matrix compose顺序计算Sharp实际[a,b,c,d]。
// edits只读；舍入沿原Math.round，镜像轴沿原flipY/flipX映射，不借工作台参数限制原编辑功能。
func imageEditArguments(edits []domain.FaceEdit) ([]string, error) {
	args := []string{}
	for _, edit := range edits {
		if edit.Action == "crop" {
			args = append(args, "crop")
			for _, value := range []float64{edit.Parameters.X, edit.Parameters.Y, edit.Parameters.Width, edit.Parameters.Height} {
				text, err := imageNumber(math.Floor(value + 0.5))
				if err != nil {
					return nil, err
				}
				args = append(args, text)
			}
			break
		}
	}
	a, b, c, d := 1.0, 0.0, 0.0, 1.0
	affine := false
	for _, edit := range edits {
		ea, eb, ec, ed := 1.0, 0.0, 0.0, 1.0
		switch edit.Action {
		case "crop":
			continue
		case "rotate":
			radians := (-edit.Parameters.Angle * math.Pi) / 180
			ea = math.Cos(radians)
			eb = math.Sin(radians)
			ec = -eb
			ed = ea
		case "mirror":
			if edit.Parameters.Axis == "horizontal" {
				ea = -1
			} else {
				ed = -1
			}
		}
		affine = true
		a, b, c, d = a*ea+c*eb, b*ea+d*eb, a*ec+c*ed, b*ec+d*ed
	}
	if affine {
		args = append(args, "affine")
		for _, value := range []float64{a, b, c, d} {
			text, err := imageNumber(value)
			if err != nil {
				return nil, err
			}
			args = append(args, text)
		}
	}
	return args, nil
}

// InspectWorkerThumbnail 从真实解码器读取尺寸/alpha能力，不修改原片或递归读取媒体目录。
func (s *Renderer) InspectWorkerThumbnail(ctx context.Context, path string) (ports.WorkerThumbnailImageInfo, error) {
	raw, err := s.native(ctx, "inspect", path, "")
	if err != nil {
		return ports.WorkerThumbnailImageInfo{}, err
	}
	var info ports.WorkerThumbnailImageInfo
	err = json.Unmarshal(raw, &info)
	return info, err
}

// DecodeWorkerThumbnail 生成一次任务自有raw像素文件；成功转移Release给调用者，失败立即回收。
func (s *Renderer) DecodeWorkerThumbnail(ctx context.Context, path string, options ports.WorkerThumbnailDecodeOptions) (ports.WorkerThumbnailPixels, error) {
	output, release, err := s.temporaryFile()
	if err != nil {
		return ports.WorkerThumbnailPixels{}, err
	}
	orientation := "auto"
	if options.Orientation != nil {
		value, err := strconv.ParseFloat(strings.TrimSpace(*options.Orientation), 64)
		if err == nil && value >= 1 && value <= 8 && math.Trunc(value) == value {
			orientation = strconv.Itoa(int(value))
		}
	}
	operation := "decode"
	if options.HistogramSource != "" {
		operation = "decode-histogram"
	}
	raw, err := s.native(ctx, operation, path, output, options.Colorspace, boolOption(options.ProcessInvalidImages), orientation, strconv.Itoa(options.Size))
	if err != nil && ctx.Err() == nil && jpegSource(path) && !options.ProcessInvalidImages {
		originalErr := err
		raw, err = s.recoverJPEG(ctx, path, output, options.Colorspace, orientation, options.Size)
		if err != nil {
			err = errors.Join(originalErr, err)
		} else {
			slog.Warn("Recovered JPEG via FFmpeg; visual integrity not guaranteed")
		}
	}
	if err != nil {
		_ = release()
		return ports.WorkerThumbnailPixels{}, err
	}
	var result struct {
		Width, Height, Channels int
		Premultiplied           bool
		Histogram               json.RawMessage
	}
	if err = json.Unmarshal(raw, &result); err != nil {
		_ = release()
		return ports.WorkerThumbnailPixels{}, err
	}
	pixels := ports.WorkerThumbnailPixels{Path: output, Width: result.Width, Height: result.Height, Channels: result.Channels, Premultiplied: result.Premultiplied, Release: release}
	if options.HistogramSource != "" && len(result.Histogram) > 0 {
		measured, cause := histogram.Decode(result.Histogram, options.HistogramSource, options.Colorspace)
		if cause != nil {
			slog.Warn("Ignoring invalid thumbnail histogram")
		} else {
			pixels.Histogram = measured
		}
	}
	return pixels, nil
}

// PreviewHistogram 只读已有未编辑预览，统一按 sRGB 统计，不回写缓存或重新读取原片。
func (s *Renderer) PreviewHistogram(ctx context.Context, path string) (*histogram.Result, error) {
	raw, err := s.native(ctx, "histogram", path, "")
	if err != nil {
		return nil, err
	}
	return histogram.Decode(raw, histogram.Preview, "srgb")
}

// RenderWorkerThumbnail 在ctx下读取已解码像素，实际应用编辑/线性缩放/ICC/编码，path由原StorageCore派生。
func (s *Renderer) RenderWorkerThumbnail(ctx context.Context, pixels ports.WorkerThumbnailPixels, options ports.WorkerThumbnailRenderOptions, path string) (ports.WorkerThumbnailImageInfo, error) {
	edits, err := imageEditArguments(options.Edits)
	if err != nil {
		return ports.WorkerThumbnailImageInfo{}, err
	}
	args := []string{options.Colorspace, options.Format, strconv.Itoa(options.Size), strconv.Itoa(options.Quality), boolOption(options.Progressive), strconv.Itoa(options.DecodingTier)}
	args = append(args, edits...)
	raw, err := s.native(ctx, "render", pixels.Path, path, args...)
	if err != nil {
		return ports.WorkerThumbnailImageInfo{}, err
	}
	var info ports.WorkerThumbnailImageInfo
	err = json.Unmarshal(raw, &info)
	return info, err
}

// HashWorkerThumbnail 实际执行原ThumbHash的RGBA前处理和Go编码，临时RGBA在返回前回收。
func (s *Renderer) HashWorkerThumbnail(ctx context.Context, pixels ports.WorkerThumbnailPixels, edits []domain.FaceEdit) ([]byte, error) {
	args, err := imageEditArguments(edits)
	if err != nil {
		return nil, err
	}
	path, release, err := s.temporaryFile()
	if err != nil {
		return nil, err
	}
	defer release()
	raw, err := s.native(ctx, "hash-pixels", pixels.Path, path, args...)
	if err != nil {
		return nil, err
	}
	var info ports.WorkerThumbnailImageInfo
	if err = json.Unmarshal(raw, &info); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return rgbaThumbHash(info.Width, info.Height, data)
}

// exif 在ctx下执行固定ExifTool参数，可选将二进制stdout直接写任务文件；普通诊断有界且不继承业务秘密。
func (s *Renderer) exif(ctx context.Context, output io.Writer, args ...string) error {
	command := exec.CommandContext(ctx, s.exiftool, args...)
	command.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	var diagnostics imageDiagnostics
	command.Stdout = output
	command.Stderr = &diagnostics
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("worker ExifTool failed: %w: %s", err, diagnostics.String())
	}
	return ctx.Err()
}

// ExtractWorkerThumbnail 沿原四标签顺序提取首个非空JPEG/JXL，未提取到返回nil；绝不完整RAW显影或改原片。
func (s *Renderer) ExtractWorkerThumbnail(ctx context.Context, input string) (*ports.WorkerThumbnailExtract, error) {
	for _, entry := range []struct{ tag, format string }{{"JpgFromRaw2", "jpeg"}, {"JpgFromRaw", "jpeg"}, {"PreviewJXL", "jxl"}, {"PreviewImage", "jpeg"}} {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		path, release, err := s.temporaryFile()
		if err != nil {
			return nil, err
		}
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			_ = release()
			return nil, err
		}
		runErr := s.exif(ctx, file, "-b", "-"+entry.tag, input)
		stat, statErr := file.Stat()
		closeErr := file.Close()
		if runErr == nil && statErr == nil && closeErr == nil && stat.Size() > 0 {
			return &ports.WorkerThumbnailExtract{Path: path, Format: entry.format, Release: release}, nil
		}
		_ = release()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, nil
}

// WriteWorkerThumbnailExif 保留原orientation数字tag和ColorSpace写入；ExifTool失败按原false返回，取消单独传播。
func (s *Renderer) WriteWorkerThumbnailExif(ctx context.Context, path string, orientation, colorspace *string) (bool, error) {
	args := []string{"-m", "-overwrite_original"}
	if orientation != nil && *orientation != "" {
		value, err := strconv.ParseFloat(strings.TrimSpace(*orientation), 64)
		if err != nil || math.IsInf(value, 0) || math.IsNaN(value) {
			return false, nil
		}
		args = append(args, "-Orientation#="+strconv.FormatFloat(value, 'g', -1, 64))
	}
	if colorspace != nil {
		args = append(args, "-ColorSpace="+*colorspace)
	}
	args = append(args, path)
	if err := s.exif(ctx, io.Discard, args...); err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	return true, nil
}

// CopyWorkerThumbnailTagGroup 仅复制原GPano组到派生图；实际工具失败保留原false语义，不修改source。
func (s *Renderer) CopyWorkerThumbnailTagGroup(ctx context.Context, group, source, target string) (bool, error) {
	if group != "XMP-GPano" {
		return false, errors.New("unsupported worker image metadata group")
	}
	if err := s.exif(ctx, io.Discard, "-m", "-TagsFromFile", source, "-XMP-GPano:all>XMP-GPano:all", "-overwrite_original", target); err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	return true, nil
}

var _ ports.WorkerThumbnailRenderer = (*Renderer)(nil)

func jpegSource(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".jpe":
		return true
	}
	return false
}

// 严格解码失败后仅允许读取一帧本地 JPEG。FFmpeg 自动处理旋转，临时 PNG 仍走原像素处理链。
func (s *Renderer) recoverJPEG(ctx context.Context, path, output, colour, orientation string, size int) ([]byte, error) {
	tmp, release, err := s.temporaryFile()
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	args := []string{"-nostdin", "-v", "error", "-xerror", "-protocol_whitelist", "file", "-threads", "1", "-f", "mjpeg"}
	if orientation != "auto" {
		args = append(args, "-noautorotate")
	}
	args = append(args, "-i", path, "-frames:v", "1", "-threads", "1", "-c:v", "png", "-f", "image2", "-update", "1", "-y", tmp)
	cmd := exec.CommandContext(ctx, mediaTool("FFMPEG"), args...)
	cmd.Env = []string{"LANG=C", "HOME=/tmp"}
	if err = cmd.Run(); err != nil {
		return nil, fmt.Errorf("JPEG fallback: %w", err)
	}
	return s.native(ctx, "decode", tmp, output, colour, "0", orientation, strconv.Itoa(size))
}

func mediaTool(name string) string {
	if path := os.Getenv("UNIMICH_WORKER_" + name); filepath.IsAbs(path) {
		return path
	}
	return "/usr/bin/" + strings.ToLower(name)
}

// 只有容器识别成功且明确报告零轨道时才能跳过，探测失败保留为可诊断错误。
func (s *VideoRenderer) NoMediaStreams(ctx context.Context, path string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, mediaTool("FFPROBE"), "-v", "error", "-protocol_whitelist", "file", "-show_entries", "format=nb_streams,format_name", "-of", "json", path)
	cmd.Env = []string{"LANG=C", "HOME=/tmp"}
	data, err := cmd.Output()
	if err != nil {
		return false, fmt.Errorf("probe missing video metadata: %w", err)
	}
	return emptyContainer(data)
}

func emptyContainer(data []byte) (bool, error) {
	var probe struct {
		Format struct {
			Streams *int   `json:"nb_streams"`
			Name    string `json:"format_name"`
		}
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return false, err
	}
	if probe.Format.Streams == nil || probe.Format.Name == "" || *probe.Format.Streams < 0 {
		return false, errors.New("incomplete container probe")
	}
	return *probe.Format.Streams == 0, nil
}
