package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
)

type hlsEncode struct {
	allowBatch        func() bool
	binary, dir, path string
	video             int
	audio             *int
	preview, qsv      bool
	variant           domain.HLSVariant
	fps               float64
	gop, index, count int
	stream            domain.HLSStream
}

type hlsMode string

const (
	hlsFullQSV   hlsMode = "qsv"
	hlsEncodeQSV hlsMode = "encode_qsv"
	hlsSoftware  hlsMode = "software"
)

// VPP 在缩放后旋转，输入尺寸使用未经旋转的原片坐标。长边与 FFmpeg scale=-2 一样取最近偶数。
func (j hlsEncode) qsvFilter() string {
	w, h := j.stream.Width, j.stream.Height
	size := min(w, h, j.variant.Resolution)
	if size <= 0 || size%2 != 0 {
		return ""
	}
	if w > h {
		w, h = 2*int(math.Round(float64(w)*float64(size)/float64(h)/2)), size
	} else {
		w, h = size, 2*int(math.Round(float64(h)*float64(size)/float64(w)/2))
	}
	filter := fmt.Sprintf("vpp_qsv=w=%d:h=%d:format=nv12:async_depth=2", w, h)
	switch j.stream.Rotation {
	case -90:
		filter += ":transpose=clock"
	case 90:
		filter += ":transpose=cclock"
	case 180, -180:
		filter += ":transpose=reversal"
	case 0:
	default:
		return ""
	}
	return filter + ",setsar=1"
}

func (j hlsEncode) mobileHD() bool {
	return !j.preview && (j.variant == mobileHEVC[0] || j.variant == mobileHEVC[1] || j.variant == mobileHEVC[3])
}

func (j hlsEncode) batchSize() int {
	if j.mobileHD() {
		return 8
	}
	return 4
}

func (j hlsEncode) args(mode hlsMode) []string {
	hardware := mode != hlsSoftware
	n := strconv.Itoa
	args := []string{"-nostdin", "-loglevel", "error", "-threads", "2", "-filter_threads", "2"}
	if hardware {
		args = append(args, "-init_hw_device", "qsv=qs:hw,child_device=/dev/dri/renderD128", "-filter_hw_device", "qs")
	}
	if mode == hlsFullQSV {
		// 显式应用一次方向，避免播放器按原始显示矩阵再次旋转。
		args = append(args, "-hwaccel", "qsv", "-hwaccel_device", "qs", "-hwaccel_output_format", "qsv", "-noautorotate", "-display_rotation:"+n(j.video), "0")
	}
	if j.index > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.9f", (float64(j.index*j.gop)-0.5)/j.fps))
	}
	args = append(args, "-i", j.path, "-map", "0:"+n(j.video), "-map_metadata", "-1")
	if j.preview || j.audio == nil {
		args = append(args, "-an")
	} else {
		args = append(args, "-map", "0:"+n(*j.audio), "-c:a", "aac", "-ar", "48000", "-ac", "2")
	}
	size := j.variant.Resolution
	if j.stream.Width%2 == 0 && j.stream.Height%2 == 0 {
		size = min(size, j.stream.Width, j.stream.Height)
	}
	filter := fmt.Sprintf("scale='if(gt(iw,ih),-2,%d)':'if(gt(iw,ih),%d,-2)',setsar=1", size, size)
	codec := j.variant.Codec
	if hardware {
		args = append(args, "-c:v", codec+"_qsv", "-preset", "veryfast", "-async_depth", "1")
		if mode == hlsFullQSV {
			filter = j.qsvFilter()
		} else {
			filter += ",format=nv12,hwupload=extra_hw_frames=16"
		}
	} else {
		filter += ",format=yuv420p"
		switch codec {
		case "h264":
			args = append(args, "-c:v", "libx264", "-preset", "veryfast", "-tune", "zerolatency", "-sc_threshold", "0")
		case "hevc":
			args = append(args, "-c:v", "libx265", "-preset", "ultrafast", "-x265-params", "pools=2:scenecut=0:open-gop=0")
		case "av1":
			args = append(args, "-c:v", "libsvtav1", "-preset", "12", "-svtav1-params", "lp=2")
		}
	}
	if codec == "hevc" {
		args = append(args, "-tag:v", "hvc1")
	}
	if j.mobileHD() {
		// 限制单秒码率突增，避免首个关键帧耗尽弱网缓冲。
		args = append(args, "-maxrate", n(j.variant.Bitrate*6/5), "-bufsize", n(j.variant.Bitrate))
	}
	// 与 API 的 CFR 帧号对齐；跳播保留原时间戳，不能让每批 fMP4 都从零开始。
	return append(args, "-vf", filter, "-threads", "2", "-bf", "0", "-b:v", n(j.variant.Bitrate), "-g", n(j.gop), "-keyint_min", n(j.gop),
		"-copyts", "-r", fmt.Sprintf("%d/%d", j.stream.PacketCount*j.stream.TimeBase, j.stream.TotalDuration),
		"-frames:v", n(min(j.batchSize(), j.count-j.index)*j.gop), "-avoid_negative_ts", "disabled", "-f", "hls", "-hls_time", "1", "-hls_list_size", "0",
		"-hls_segment_type", "fmp4", "-hls_fmp4_init_filename", "init.mp4", "-hls_segment_options", "movflags=+frag_discont",
		"-hls_flags", "temp_file", "-hls_segment_filename", "seg_%d.m4s", "-start_number", n(j.index), "playlist.m3u8")
}

func hlsNonempty(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func (j hlsEncode) render(ctx context.Context, slots chan struct{}, ready func(int)) error {
	if !filepath.IsAbs(j.path) {
		return errors.New("invalid HLS source path")
	}
	if hlsNonempty(filepath.Join(j.dir, "init.mp4")) && hlsNonempty(filepath.Join(j.dir, fmt.Sprintf("seg_%d.m4s", j.index))) {
		ready(j.index)
		return nil
	}
	queued := time.Now()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case slots <- struct{}{}:
	}
	defer func() { <-slots }()
	wait := time.Since(queued)
	if err := os.MkdirAll(j.dir, 0755); err != nil {
		return err
	}
	if j.allowBatch != nil && !j.allowBatch() {
		return errors.New("HLS cache budget exhausted")
	}
	if j.variant == mobileHEVC[2] {
		return j.originalBatch(ctx, ready)
	}
	modes := []hlsMode{hlsSoftware}
	if j.qsv && !j.preview && (j.variant.Codec == "h264" || j.variant.Codec == "hevc") {
		modes = []hlsMode{hlsEncodeQSV, hlsSoftware}
		if j.qsvFilter() != "" {
			modes = []hlsMode{hlsFullQSV, hlsEncodeQSV, hlsSoftware}
		}
	}
	for _, mode := range modes {
		started := time.Now()
		first := time.Duration(0)
		onReady := func(i int) {
			if i == j.index {
				first = time.Since(started)
			}
			ready(i)
		}
		published, err := j.encodeAttempt(ctx, mode, onReady)
		// 仅记录汇总耗时，不记录文件名、地址和会话标识。
		if j.index == 0 || err != nil {
			slog.Info("HLS encode batch", "mode", string(mode), "codec", j.variant.Codec, "segment", j.index, "slot_ms", wait.Milliseconds(), "first_ms", first.Milliseconds(), "elapsed_ms", time.Since(started).Milliseconds(), "published", published, "failed", err != nil)
		}
		// 已发布的初始化与媒体分片不可混用不同编码器，所有尝试共用原任务超时。
		if err == nil || published || ctx.Err() != nil || mode == hlsSoftware {
			if published && j.mobileHD() {
				if e := pruneHLSSegments(j.dir, j.index, j.index+j.batchSize()-1, 60); e != nil && err == nil {
					return e
				}
			}
			return err
		}
	}
	return errors.New("no HLS encoder")
}

var errHLSFirstSegment = errors.New("HLS first segment stalled")

// 移动端的每批首片通常不到一秒。若全硬件管线没有任何产出，只重启一次，
// 沿用原槽位和整批截止时间。已发布分片或会话取消后不能重启。
func (j hlsEncode) encodeAttempt(ctx context.Context, mode hlsMode, ready func(int)) (bool, error) {
	if mode != hlsFullQSV || !j.mobileHD() {
		return j.batch(ctx, mode, ready, 0)
	}
	const firstWait = 3 * time.Second
	published, err := j.batch(ctx, mode, ready, firstWait)
	if published || !errors.Is(err, errHLSFirstSegment) || ctx.Err() != nil {
		return published, err
	}
	slog.Warn("HLS retry before first segment", "segment", j.index, "wait_ms", firstWait.Milliseconds())
	return j.batch(ctx, mode, ready, 0)
}

// 每批在独立目录封装，首段完成才公开初始化文件。临时目录与目标同卷，rename 原子发布。
func (j hlsEncode) batch(ctx context.Context, mode hlsMode, ready func(int), firstWait time.Duration) (bool, error) {
	temp, err := os.MkdirTemp(j.dir, ".batch-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(temp)
	cmd := exec.CommandContext(ctx, j.binary, j.args(mode)...)
	cmd.Dir = temp
	if err = cmd.Start(); err != nil {
		return false, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	started := time.Now()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	next := j.index
	publish := func() error {
		for next < min(j.index+j.batchSize(), j.count) {
			file := fmt.Sprintf("seg_%d.m4s", next)
			source := filepath.Join(temp, file)
			if !hlsNonempty(source) {
				break
			}
			if next == j.index && !hlsNonempty(filepath.Join(j.dir, "init.mp4")) {
				init := filepath.Join(temp, "init.mp4")
				if !hlsNonempty(init) {
					break
				}
				if err := os.Rename(init, filepath.Join(j.dir, "init.mp4")); err != nil {
					return err
				}
			}
			if err := os.Rename(source, filepath.Join(j.dir, file)); err != nil {
				return err
			}
			ready(next)
			next++
		}
		return nil
	}
	for {
		select {
		case err = <-done:
			if err == nil {
				err = publish()
			}
			if err == nil && next == j.index {
				err = errors.New("empty HLS output")
			}
			return next > j.index, err
		case <-ticker.C:
			err = publish()
			if err == nil && firstWait > 0 && next == j.index && time.Since(started) >= firstWait {
				err = errHLSFirstSegment
			}
			if err != nil {
				_ = cmd.Process.Kill()
				<-done
				return next > j.index, err
			}
		}
	}
}
