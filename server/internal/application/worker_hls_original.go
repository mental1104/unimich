package application

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 只复制原始视频和音轨。四秒一批，限制临时空间和其他档位等待时间。
func (j hlsEncode) originalBatch(ctx context.Context, ready func(int)) error {
	if j.preview || j.audio == nil || j.gop != 60 || math.Abs(j.fps-60000.0/1001) > 0.001 || j.stream.Rotation != 0 || j.stream.Width != 3840 || j.stream.Height != 2160 {
		return errors.New("unsupported original stream")
	}
	tmp, err := os.MkdirTemp(j.dir, ".original-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	frames := min(240, j.stream.OutputFrames-j.index*60)
	if frames <= 0 {
		return errors.New("invalid original position")
	}
	args := []string{"-nostdin", "-loglevel", "error"}
	if j.index > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", float64(j.index)*1.001))
	}
	args = append(args, "-i", j.path, "-map", "0:"+strconv.Itoa(j.video), "-map", "0:"+strconv.Itoa(*j.audio), "-map_metadata", "-1", "-c", "copy", "-tag:v", "hvc1", "-copyts", "-frames:v", strconv.Itoa(frames), "-avoid_negative_ts", "disabled", "-f", "hls", "-hls_time", "0.5", "-hls_list_size", "0", "-hls_segment_type", "fmp4", "-hls_fmp4_init_filename", "init.mp4", "-hls_segment_options", "movflags=+frag_discont", "-hls_segment_filename", "part_%d.m4s", "playlist.m3u8")
	cmd := exec.CommandContext(ctx, j.binary, args...)
	cmd.Dir = tmp
	if err = cmd.Run(); err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(tmp, "playlist.m3u8"))
	if err != nil {
		return err
	}
	if !validOriginalParts(string(data), frames) {
		return errors.New("original fragment timing changed")
	}
	initPath := filepath.Join(j.dir, "init.mp4")
	initTmp := filepath.Join(tmp, "init.mp4")
	init, err := os.ReadFile(initTmp)
	if err != nil || len(init) == 0 {
		return errors.New("missing original init")
	}
	if old, e := os.ReadFile(initPath); e == nil {
		if !bytes.Equal(old, init) {
			return errors.New("original init changed")
		}
	} else if !os.IsNotExist(e) {
		return e
	} else if err = os.Rename(initTmp, initPath); err != nil {
		return err
	}
	for i := 0; i*60 < frames; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := fmt.Sprintf("seg_%d.m4s", j.index+i)
		target := filepath.Join(j.dir, name)
		if !hlsNonempty(target) {
			path := filepath.Join(tmp, name)
			if err := joinOriginalParts(tmp, path, i*2, min(2, (frames-i*60+29)/30)); err != nil {
				return err
			}
			if err := os.Rename(path, target); err != nil {
				return err
			}
		}
		ready(j.index + i)
	}
	return pruneHLSSegments(j.dir, j.index, j.index+(frames-1)/60, 48)
}

func validOriginalParts(playlist string, frames int) bool {
	if frames < 1 || frames > 240 {
		return false
	}
	for _, line := range strings.Split(playlist, "\n") {
		if !strings.HasPrefix(line, "#EXTINF:") {
			continue
		}
		duration, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimPrefix(line, "#EXTINF:"), ","), 64)
		n := min(30, frames)
		if err != nil || n <= 0 || math.IsNaN(duration) || math.Abs(duration-float64(n)*1001/60000) > 0.00001 {
			return false
		}
		frames -= n
	}
	return frames == 0
}

func joinOriginalParts(dir, path string, start, count int) error {
	dst, err := os.Create(path)
	if err != nil {
		return err
	}
	for i := start; i < start+count; i++ {
		src, e := os.Open(filepath.Join(dir, fmt.Sprintf("part_%d.m4s", i)))
		if e != nil {
			dst.Close()
			return e
		}
		n, e := io.Copy(dst, src)
		src.Close()
		if e != nil || n == 0 {
			dst.Close()
			return errors.New("incomplete original fragment")
		}
	}
	return dst.Close()
}

// 目录只属于当前会话的单个档位。保留最近生成的分片，已经打开的文件由读取者持有。
// 跳播回到已淘汰区间时，现有的缺片调度会重新封装。
func pruneHLSSegments(dir string, first, last, limit int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	type segment struct {
		name    string
		changed time.Time
	}
	var old []segment
	total := 0
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		name := e.Name()
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "seg_"), ".m4s"))
		if err != nil || n < 0 || name != fmt.Sprintf("seg_%d.m4s", n) {
			continue
		}
		total++
		if n >= first && n <= last {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		old = append(old, segment{name, info.ModTime()})
	}
	if total <= limit {
		return nil
	}
	sort.Slice(old, func(i, j int) bool { return old[i].changed.Before(old[j].changed) })
	for _, s := range old[:min(len(old), total-limit)] {
		if err := os.Remove(filepath.Join(dir, s.name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
