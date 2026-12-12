package application

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
)

type hlsEncode struct {
	binary, dir, path string
	video             int
	audio             *int
	preview, qsv      bool
	variant           domain.HLSVariant
	fps               float64
	gop, index, count int
	stream            domain.HLSStream
}

func (j hlsEncode) args(hardware bool) []string {
	n := strconv.Itoa
	args := []string{"-nostdin", "-loglevel", "error", "-threads", "2", "-filter_threads", "2"}
	if hardware {
		args = append(args, "-init_hw_device", "qsv=qs:hw,child_device=/dev/dri/renderD128", "-filter_hw_device", "qs")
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
		filter += ",format=nv12,hwupload=extra_hw_frames=16"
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
	// 与 API 的 CFR 帧号对齐；跳播保留原时间戳，不能让每批 fMP4 都从零开始。
	return append(args, "-vf", filter, "-threads", "2", "-bf", "0", "-b:v", n(j.variant.Bitrate), "-g", n(j.gop), "-keyint_min", n(j.gop),
		"-copyts", "-r", fmt.Sprintf("%d/%d", j.stream.PacketCount*j.stream.TimeBase, j.stream.TotalDuration),
		"-frames:v", n(min(4, j.count-j.index)*j.gop), "-avoid_negative_ts", "disabled", "-f", "hls", "-hls_time", "1", "-hls_list_size", "0",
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
	select {
	case <-ctx.Done():
		return ctx.Err()
	case slots <- struct{}{}:
	}
	defer func() { <-slots }()
	if err := os.MkdirAll(j.dir, 0755); err != nil {
		return err
	}
	if j.qsv && j.variant.Codec != "av1" {
		published, err := j.batch(ctx, true, ready)
		if err == nil || published || ctx.Err() != nil {
			return err
		}
	}
	_, err := j.batch(ctx, false, ready)
	return err
}

// 每批在独立目录封装，首段完成才公开初始化文件。临时目录与目标同卷，rename 原子发布。
func (j hlsEncode) batch(ctx context.Context, hardware bool, ready func(int)) (bool, error) {
	temp, err := os.MkdirTemp(j.dir, ".batch-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(temp)
	cmd := exec.CommandContext(ctx, j.binary, j.args(hardware)...)
	cmd.Dir = temp
	if err = cmd.Start(); err != nil {
		return false, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	next := j.index
	publish := func() error {
		for next < min(j.index+4, j.count) {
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
			if err = publish(); err != nil {
				_ = cmd.Process.Kill()
				<-done
				return next > j.index, err
			}
		}
	}
}
