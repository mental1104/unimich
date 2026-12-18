package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// 单个原片读取者，避免机械盘在几段大视频之间来回寻道。
// 只缓存解码后的音频。打开后立即解除目录项，断连和进程退出也会释放临时文件。
type stagedWave struct {
	pendingJob
	file *os.File
	err  error
}

func (w stagedWave) close() {
	if w.file != nil {
		w.file.Close()
	}
}

func decodeDirect(ctx context.Context, path, cache string) (*os.File, error) {
	f, err := os.CreateTemp(cache, ".pcm-")
	if err != nil {
		return nil, err
	}
	if err = os.Remove(f.Name()); err != nil {
		f.Close()
		return nil, err
	}
	// 通过可寻址的文件描述符让 FFmpeg 回填 WAV 头。超限时丢弃并走兼容路径。
	args := []string{"-nostdin", "-v", "error", "-xerror", "-protocol_whitelist", "file"}
	if st, e := os.Stat(path); e == nil && st.Size() >= 128<<20 {
		args = append(args, "-avioflags", "direct")
	}
	args = append(args, "-i", path, "-map", "0:a:0", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", "-fs", "134217728", "-f", "wav", "-y", "/proc/self/fd/3")
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	cmd.ExtraFiles = []*os.File{f}
	if err = cmd.Run(); err != nil {
		f.Close()
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || st.Size() <= 44 || st.Size() >= 128<<20 {
		f.Close()
		return nil, invalid
	}
	return f, nil
}

func stage(ctx context.Context, a asset, cache string) (*os.File, error) {
	if cache != "" {
		if f, err := decodeDirect(ctx, a.path, cache); err == nil {
			return f, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	// 无音轨、未启用 SSD 或快速路径失败，沿用原判定，不能将解码错误当成无声。
	dir, err := os.MkdirTemp("", "speech-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	found, err := audio(ctx, a.path, dir)
	if err != nil {
		return nil, badAudio
	}
	if !found {
		return nil, nil
	}
	return os.Open(filepath.Join(dir, "audio.wav"))
}

func prefetch(ctx context.Context, jobs []asset, cache string) <-chan stagedWave {
	depth := 0
	if cache != "" {
		depth = 3
	}
	queue := make(chan stagedWave, depth)
	go func() {
		defer close(queue)
		for _, a := range jobs {
			if ctx.Err() != nil {
				return
			}
			start := time.Now()
			task, cancel := context.WithTimeout(ctx, 4*time.Hour)
			f, err := stage(task, a, cache)
			cancel()
			w := stagedWave{pendingJob{a, start}, f, err}
			select {
			case queue <- w:
			case <-ctx.Done():
				w.close()
				return
			}
		}
	}()
	return queue
}

// 提取长片期间仍可立即接收并发布已完成的短片。只有发送成功才分配序号。
func pump(ctx context.Context, queue <-chan stagedWave, replies <-chan reply, pending map[uint32]pendingJob, seq *uint32, out io.Writer, saveResult func(pendingJob, result, error) error) error {
	for queue != nil || len(pending) > 0 {
		input := queue
		if len(pending) >= window {
			input = nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-replies:
			if !ok {
				return io.ErrUnexpectedEOF
			}
			job, err := accept(pending, msg)
			if err != nil {
				return err
			}
			if err = saveResult(job, msg.Result, nil); err != nil {
				return err
			}
		case w, ok := <-input:
			if !ok {
				return nil
			}
			if w.err != nil && w.err != badAudio {
				w.close()
				return w.err
			}
			if w.file == nil {
				if err := saveResult(w.pendingJob, result{State: "noAudio"}, w.err); err != nil {
					return err
				}
				continue
			}
			err := sendWave(out, w.file, *seq+1)
			w.close()
			if err != nil {
				return err
			}
			*seq++
			pending[*seq] = w.pendingJob
		}
	}
	return nil
}
