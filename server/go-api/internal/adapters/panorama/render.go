package panorama

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// Tools 固定媒体工具与SDK根目录；只由装配层读取原环境，不接受HTTP命令或参数片段。
type Tools struct{ Probe, Encoder, SDK string }

// DefaultTools 保留原PATH命令和SDK默认目录；SDK为空时采用原/opt/insta360。
func DefaultTools(sdk string) Tools {
	if sdk == "" {
		sdk = "/opt/insta360"
	}
	return Tools{Probe: "ffprobe", Encoder: "ffmpeg", SDK: sdk}
}

// marshalState 保留私有状态JSON字段，未知浮点不能发布为成功状态。
func marshalState(value any) ([]byte, error) { return domain.FutoJSON(value) }

// newStateID 使用与其他原生用例一致的随机UUID，临时文件名不含照片或用户信息。
func newStateID() string { return domain.NewFutoUUID() }

// tailWriter 只保留媒体子进程最后4096字节诊断，不无限累积或向HTTP返回底层路径。
type tailWriter struct{ data []byte }

// Write 消费全部p但只保留固定尾部；由单一stderr复制协程拥有，不与读取并发。
func (w *tailWriter) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) >= 4096 {
		w.data = append(w.data[:0], p[len(p)-4096:]...)
		return n, nil
	}
	w.data = append(w.data, p...)
	if len(w.data) > 4096 {
		w.data = append(w.data[:0], w.data[len(w.data)-4096:]...)
	}
	return n, nil
}

// probe 在ctx和原独立超时内读取固定ffprobe JSON；命令参数全由服务端给定，输出限制65,536字节。
func probe(ctx context.Context, tool string, args []string, timeout time.Duration, out any) error {
	child, stop := context.WithTimeout(ctx, timeout)
	defer stop()
	command := exec.CommandContext(child, tool, args...)
	command.Stderr = io.Discard
	stdout, e := command.StdoutPipe()
	if e != nil {
		return e
	}
	if e = command.Start(); e != nil {
		return e
	}
	raw, readError := io.ReadAll(io.LimitReader(stdout, 65537))
	if len(raw) > 65536 {
		_ = command.Process.Kill()
		_ = command.Wait()
		return errors.New("probe output exceeded limit")
	}
	waitError := command.Wait()
	if readError != nil {
		return readError
	}
	if waitError != nil {
		return waitError
	}
	return json.Unmarshal(raw, out)
}

// export 在ctx和六小时上限内执行固定SDK/编码命令，不经shell，不向HTTP/日志输出原片路径。
func export(ctx context.Context, tool string, args []string) error {
	child, stop := context.WithTimeout(ctx, 6*time.Hour)
	defer stop()
	command := exec.CommandContext(child, tool, args...)
	tail := &tailWriter{}
	command.Stderr = tail
	if e := command.Run(); e != nil {
		var exit *exec.ExitError
		if errors.As(e, &exit) {
			signal := "null"
			if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
				signal = strings.ToUpper(status.Signal().String())
			}
			return fmt.Errorf("SDK export failed code=%d signal=%s: %s", exit.ExitCode(), signal, string(tail.data))
		}
		return e
	}
	return nil
}

// decimalNumber 限定原十进制字符串语法，避免接受非JS格式的Inf或十六进制浮点。
var decimalNumber = regexp.MustCompile(`^[+-]?(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

// radixNumber 只允许原无符号整数进制前缀；+0x等写法仍应产生NaN。
var radixNumber = regexp.MustCompile(`^0(?:[xX][0-9a-fA-F]+|[bB][01]+|[oO][0-7]+)$`)

// number 复现ffprobe标量字符串的Number转换；NaN/无穷交给原布局/时长校验拒绝。
func number(text string) float64 {
	text = strings.Trim(text, "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff")
	if text == "" {
		return 0
	}
	if text == "Infinity" || text == "+Infinity" {
		return math.Inf(1)
	}
	if text == "-Infinity" {
		return math.Inf(-1)
	}
	if radixNumber.MatchString(text) {
		base := 16
		switch text[1] {
		case 'b', 'B':
			base = 2
		case 'o', 'O':
			base = 8
		}
		integer, _ := new(big.Int).SetString(text[2:], base)
		value, _ := new(big.Float).SetInt(integer).Float64()
		return value
	}
	if !decimalNumber.MatchString(text) {
		return math.NaN()
	}
	value, e := strconv.ParseFloat(text, 64)
	if e != nil && !math.IsInf(value, 0) {
		return math.NaN()
	}
	return value
}

// finite 检查媒体工具数值能否用于时长、分片或维度，不允许NaN/无穷成为成功状态。
func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

// RenderMP4 在调用方持有共享OS锁时生成完整MP4；只有校验后的文件才rename进入缓存。
// notify只接收原STARTED/CACHED确认，不接收诊断；ctx取消保留中断现场供原陈旧锁/半成品恢复规则识别。
func (f *Files) RenderMP4(ctx context.Context, p domain.PanoramaReference, tools Tools, notify io.Writer) (result error) {
	output, e := f.Output(p)
	if e != nil {
		return e
	}
	partial := filepath.Join(p.Root, p.Key+"."+newStateID()+".partial.mp4")
	if info, e := os.Stat(output); e == nil && info.Size() > 0 {
		_, e = io.WriteString(notify, "CACHED\n")
		return e
	}
	if e = writeAtomic(ctx, filepath.Join(p.Root, "active.json"), stateRecord{p.Key, domain.PanoramaProcessing}); e != nil {
		return e
	}
	if _, e = io.WriteString(notify, "STARTED\n"); e != nil {
		return e
	}
	stage := "storage"
	// 原进程被容器终止时可能保留processing/半成品；不要把取消伪造成已经完整执行的失败恢复。
	defer func() {
		if result == nil || ctx.Err() != nil {
			return
		}
		message := strings.ReplaceAll(strings.ReplaceAll(result.Error(), p.Input, "[input]"), partial, "[output]")
		failure := struct {
			Stage   string `json:"stage"`
			Message string `json:"message,omitempty"`
		}{stage, message}
		if e := writeAtomic(ctx, filepath.Join(p.Root, p.Key+".error.json"), failure); e != nil {
			result = e
			return
		}
		_ = os.Remove(partial)
		if e := writeAtomic(ctx, filepath.Join(p.Root, p.Key+".json"), stateRecord{p.Key, domain.PanoramaFailed}); e != nil {
			result = e
			return
		}
		if e := writeAtomic(ctx, filepath.Join(p.Root, "active.json"), stateRecord{p.Key, domain.PanoramaFailed}); e != nil {
			result = e
		}
	}()
	if e = reserve(ctx, p.Root); e != nil {
		return e
	}
	stage = "probe"
	var source struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			Type          string `json:"codec_type"`
			Width, Height int
		} `json:"streams"`
	}
	if e = probe(ctx, tools.Probe, []string{"-v", "error", "-show_entries", "format=duration:stream=codec_type,width,height", "-of", "json", p.Input}, time.Minute, &source); e != nil {
		return e
	}
	width := 0
	count := 0
	valid := true
	for _, s := range source.Streams {
		if s.Type != "video" {
			continue
		}
		if count == 0 {
			width = s.Width
		}
		count++
		valid = valid && s.Width == width && s.Height == s.Width
	}
	seconds := number(source.Format.Duration)
	if !finite(seconds) || seconds <= 0 || count != 2 || width == 0 || !valid {
		return errors.New("Unsupported INSV layout")
	}
	stage = "stitch"
	loader := filepath.Join(tools.SDK, "lib/ld-linux-x86-64.so.2")
	encoded, e := domain.FutoJSON(seconds + 1)
	if e != nil {
		return e
	}
	args := []string{"--library-path", filepath.Join(tools.SDK, "lib"), filepath.Join(tools.SDK, "bin/insta360-export"), p.Input, partial, "1920", "960", string(encoded)}
	if e = export(ctx, loader, args); e != nil {
		return e
	}
	stage = "verify"
	var verify struct {
		Streams []struct{ Width, Height int } `json:"streams"`
		Format  struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if e = probe(ctx, tools.Probe, []string{"-v", "error", "-select_streams", "v:0", "-show_entries", "stream=width,height:format=duration", "-of", "json", partial}, 30*time.Second, &verify); e != nil {
		return e
	}
	duration := number(verify.Format.Duration)
	if len(verify.Streams) == 0 || verify.Streams[0].Width != 1920 || verify.Streams[0].Height != 960 || !finite(duration) || math.Abs(duration-seconds) > 0.25 {
		return errors.New("Incomplete panorama output")
	}
	var disk syscall.Statfs_t
	if e = syscall.Statfs(p.Root, &disk); e != nil {
		return e
	}
	if float64(disk.Bavail)*float64(disk.Bsize) < 1024*1024*1024 {
		return errors.New("Preview storage full")
	}
	if e = os.Rename(partial, output); e != nil {
		return e
	}
	if e = writeAtomic(ctx, filepath.Join(p.Root, p.Key+".json"), stateRecord{p.Key, domain.PanoramaReady}); e != nil {
		return e
	}
	return writeAtomic(ctx, filepath.Join(p.Root, "active.json"), stateRecord{p.Key, domain.PanoramaReady})
}
