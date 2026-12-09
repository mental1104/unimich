package workerthumbnails

import (
	"context"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/ports"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// VideoRenderer 借用固定ffmpeg绝对路径，不启动硬件会话；原ThumbnailConfig本身不选择HW分支。
type VideoRenderer struct{ binary, nice string }

// NewVideoRenderer 只检查执行文件，构造不读取视频，不继承shell命令模板。
func NewVideoRenderer(binary string) (*VideoRenderer, error) {
	if !filepath.IsAbs(binary) {
		return nil, errors.New("absolute worker ffmpeg path required")
	}
	if _, err := exec.LookPath(binary); err != nil {
		return nil, err
	}
	nice, err := exec.LookPath("nice")
	if err != nil {
		return nil, err
	}
	return &VideoRenderer{binary, nice}, nil
}

// WorkerThumbnailVideoArguments 保留冻结ThumbnailConfig的输入选项、顺序、场景挑帧、缩放、tonemap与像素格式。
// source/target均由业务确定，不从任务payload追加任意ffmpeg参数；target后缀交给原编码器自动选择。
func WorkerThumbnailVideoArguments(source, target string, video ports.WorkerThumbnailVideo, size int, tonemap string) []string {
	args := []string{}
	if video.FormatName != "mpegts" {
		args = append(args, "-skip_frame", "nointra")
	}
	args = append(args, "-sws_flags", "accurate_rnd+full_chroma_int")
	overrides := []string{}
	if video.ColorPrimaries == 0 {
		overrides = append(overrides, "colour_primaries=1")
	}
	if video.ColorMatrix == 3 {
		overrides = append(overrides, "matrix_coefficients=1")
	}
	if video.ColorTransfer == 0 {
		overrides = append(overrides, "transfer_characteristics=1")
	}
	if len(overrides) > 0 {
		args = append(args, "-bsf:"+strconv.Itoa(video.Index), video.CodecName+"_metadata="+strings.Join(overrides, ":"))
	}
	args = append(args, "-i", source, "-y", "-fps_mode", "vfr", "-frames:v", "1", "-update", "1", "-movflags", "faststart", "-fps_mode", "passthrough", "-v", "verbose")
	filters := []string{"fps=12:start_time=0:eof_action=pass:round=down", "thumbnail=12", `select=gt(scene\,0.1)-eq(prev_selected_n\,n)+isnan(prev_selected_n)+gt(n\,20)`, "trim=end_frame=2", "reverse"}
	if size%2 != 0 {
		size--
	}
	if min(video.Width, video.Height) > size || video.Width%2 != 0 || video.Height%2 != 0 {
		vertical := (video.Height > video.Width) != (video.Rotation == 90 || video.Rotation == -90)
		scale := "-2:" + strconv.Itoa(size)
		if vertical {
			scale = strconv.Itoa(size) + ":-2"
		}
		filters = append(filters, "scale="+scale+":flags=lanczos+accurate_rnd+full_chroma_int:out_range=pc")
	}
	if tonemap != "disabled" && (video.ColorTransfer == 16 || video.ColorTransfer == 18) {
		filters = append(filters, "tonemapx=tonemap="+tonemap+":desat=0:p=bt709:t=bt709:m=bt709:r=pc:peak=100:format=yuv420p")
	} else if !strings.HasSuffix(video.PixelFormat, "420p") {
		filters = append(filters, "format=yuv420p")
	}
	return append(args, "-vf", strings.Join(filters, ","), target)
}

// RenderWorkerThumbnailVideo 执行实际ffmpeg并等待退出；取消杀死本次进程，读取诊断有界，不自删已有输出。
func (s *VideoRenderer) RenderWorkerThumbnailVideo(ctx context.Context, source, target string, video ports.WorkerThumbnailVideo, size int, tonemap string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// 原fluent-ffmpeg使用niceness:10；保持后台优先级，避免Go接管后无意争抢前台CPU。
	args := append([]string{"-n", "10", s.binary}, WorkerThumbnailVideoArguments(source, target, video, size, tonemap)...)
	command := exec.CommandContext(ctx, s.nice, args...)
	command.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C", "LC_ALL=C", "HOME=/tmp"}
	diagnostics := &imageDiagnostics{}
	command.Stdout = diagnostics
	command.Stderr = diagnostics
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("worker thumbnail ffmpeg: %w: %s", err, diagnostics.String())
	}
	return nil
}

var _ ports.WorkerThumbnailVideoRenderer = (*VideoRenderer)(nil)
