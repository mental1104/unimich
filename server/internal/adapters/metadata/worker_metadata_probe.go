package metadata

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// WorkerMetadataProbe 使用角色提供的ffprobe，沿原fluent-ffmpeg文本扁平化解析，不引入运行时Node。
// 每次进程由ctx拥有，退出前读完stdout/stderr并等待回收；不在构造时探测媒体或启动进程。
type WorkerMetadataProbe struct{ binary string }

// NewWorkerMetadataProbe 借用binary工具路径，不搜索下载或更换既有工具版本。
func NewWorkerMetadataProbe(binary string) *WorkerMetadataProbe {
	return &WorkerMetadataProbe{binary: binary}
}

// workerMetadataIntegerPrefix/FloatPrefix 对齐原parseInt/parseFloat前缀语法，N/A与缺失归0或null由调用方决定。
var workerMetadataIntegerPrefix = regexp.MustCompile(`^[+-]?[0-9]+`)
var workerMetadataFloatPrefix = regexp.MustCompile(`^[+-]?(?:(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][+-]?[0-9]+)?|Infinity)`)

// workerMetadataNumber 读取value的原数值前缀，integer选择parseInt；失败返回nil，保留显式0。
func workerMetadataNumber(value string, integer bool) *float64 {
	text := strings.TrimSpace(value)
	pattern := workerMetadataFloatPrefix
	if integer {
		pattern = workerMetadataIntegerPrefix
	}
	match := pattern.FindString(text)
	if match == "" {
		return nil
	}
	number, err := strconv.ParseFloat(match, 64)
	if err != nil && math.IsNaN(number) {
		return nil
	}
	return &number
}

// workerMetadataInt 是原parseInt(v)||0；缺失/N/A为0，负数保留。
func workerMetadataInt(value string) float64 {
	if number := workerMetadataNumber(value, true); number != nil {
		return *number
	}
	return 0
}

// workerMetadataFloat 是原parseFloat(v)||0，不把N/A变成持久化NaN。
func workerMetadataFloat(value string) float64 {
	if number := workerMetadataNumber(value, false); number != nil {
		return *number
	}
	return 0
}

// workerMetadataOptional 只把空或缺失codecName视为null，不把其他字符串翻译为不同codec。
func workerMetadataOptional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// workerMetadataRational 保留原Number分子/分母真值规则；缺省分母1，零或NaN为无时基。
func workerMetadataRational(value string, delimiter string) (float64, float64, bool) {
	if value == "" {
		return 0, 0, false
	}
	parts := strings.Split(value, delimiter)
	number := func(text string) float64 {
		v, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if err != nil {
			if text == "" {
				return 0
			}
			return math.NaN()
		}
		return v
	}
	num, den := number(parts[0]), float64(1)
	if len(parts) > 1 {
		den = number(parts[1])
	}
	return num, den, num != 0 && den != 0 && !math.IsNaN(num) && !math.IsNaN(den)
}

// workerMetadataEnum 把原ffprobe常见PascalCase映射对应的字段转为枚举码，缺失/未知保持nil。
func workerMetadataEnum(value string, values map[string]float64) *float64 {
	normalized := strings.ToLower(strings.NewReplacer("-", "", "_", "", " ", "", ".", "").Replace(value))
	if number, ok := values[normalized]; ok {
		return &number
	}
	return nil
}

var workerMetadataPrimaries = map[string]float64{"reserved": 0, "bt709": 1, "unknown": 2, "bt470m": 4, "bt470bg": 5, "smpte170m": 6, "smpte240m": 7, "film": 8, "bt2020": 9, "smpte428": 10, "smpte431": 11, "smpte432": 12, "ebu3213": 22}
var workerMetadataTransfer = map[string]float64{"reserved": 0, "bt709": 1, "unknown": 2, "bt470m": 4, "bt470bg": 5, "smpte170m": 6, "smpte240m": 7, "linear": 8, "log100": 9, "log316": 10, "iec6196624": 11, "bt1361e": 12, "iec6196621": 13, "bt202010": 14, "bt202012": 15, "smpte2084": 16, "smpte428": 17, "aribstdb67": 18}
var workerMetadataMatrix = map[string]float64{"gbr": 0, "bt709": 1, "unknown": 2, "reserved": 3, "fcc": 4, "bt470bg": 5, "smpte170m": 6, "smpte240m": 7, "ycgco": 8, "bt2020nc": 9, "bt2020c": 10, "smpte2085": 11, "chromaderivednc": 12, "chromaderivedc": 13, "ictcp": 14}
var workerMetadataH264 = map[string]float64{"constrainedbaseline": 66, "baseline": 66, "main": 77, "extended": 88, "constrainedhigh": 100, "progressivehigh": 100, "high": 100, "high10": 110, "high422": 122, "high444predictive": 244}
var workerMetadataHevc = map[string]float64{"main": 1, "main10": 2, "mainstillpicture": 3, "rext": 4}
var workerMetadataAv1 = map[string]float64{"main": 0, "high": 1, "professional": 2}
var workerMetadataAac = map[string]float64{"main": 1, "lc": 2, "ssr": 3, "ltp": 4, "heaac": 5, "ld": 23, "heaacv2": 29, "eld": 39, "xheaac": 42}

// workerMetadataProbeBlocks 按原fluent解析忽略嵌套section标记但保留其中平铺键，TAG:和DISPOSITION:在映射层使用。
func workerMetadataProbeBlocks(raw string) ([]map[string]string, map[string]string) {
	streams := []map[string]string{}
	format := map[string]string{}
	var current map[string]string
	for _, line := range strings.FieldsFunc(raw, func(r rune) bool { return r == '\r' || r == '\n' }) {
		lower := strings.ToLower(line)
		if lower == "[stream]" {
			current = map[string]string{}
			streams = append(streams, current)
			continue
		}
		if lower == "[format]" {
			current = format
			continue
		}
		if lower == "[/stream]" || lower == "[/format]" {
			current = nil
			continue
		}
		if current == nil || strings.HasPrefix(line, "[") {
			continue
		}
		if key, value, ok := strings.Cut(line, "="); ok {
			current[key] = value
		}
	}
	return streams, format
}

// workerMetadataColor 按原parseEnum缺失值回退Unknown=2，保留合法枚举0。
func workerMetadataColor(value string, values map[string]float64) float64 {
	if parsed := workerMetadataEnum(value, values); parsed != nil {
		return *parsed
	}
	return 2
}

// ProbeWorkerMetadata 在ctx下使用原-show_streams/-show_format文本输出，过滤封面图/unknown音轨并稳定排序默认流与bitrate。
func (s *WorkerMetadataProbe) ProbeWorkerMetadata(ctx context.Context, path string, countFrames bool) (ports.WorkerMetadataVideoInfo, error) {
	args := []string{"-show_streams", "-show_format"}
	if countFrames {
		args = append(args, "-count_packets")
	}
	args = append(args, path)
	command := exec.CommandContext(ctx, s.binary, args...)
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return ports.WorkerMetadataVideoInfo{}, ctx.Err()
		}
		return ports.WorkerMetadataVideoInfo{}, fmt.Errorf("ffprobe failed: %w: %s", err, stderr.String())
	}
	streams, format := workerMetadataProbeBlocks(stdout.String())
	sort.SliceStable(streams, func(i, j int) bool {
		a, b := streams[i], streams[j]
		ad, bd := workerMetadataInt(a["DISPOSITION:default"]), workerMetadataInt(b["DISPOSITION:default"])
		if ad != bd {
			return ad > bd
		}
		return workerMetadataInt(a["bit_rate"]) > workerMetadataInt(b["bit_rate"])
	})
	out := ports.WorkerMetadataVideoInfo{Format: ports.WorkerMetadataVideoFormat{FormatName: workerMetadataOptional(format["format_name"]), FormatLongName: workerMetadataOptional(format["format_long_name"]), Duration: workerMetadataFloat(format["duration"]), Bitrate: workerMetadataInt(format["bit_rate"])}, VideoStreams: []ports.WorkerMetadataVideoStream{}, AudioStreams: []ports.WorkerMetadataAudioStream{}}
	// 过滤前确认零轨道，封面、字幕或未识别编码不算空容器。
	out.Format.NoMediaStreams = len(streams) == 0 && format["nb_streams"] == "0" && format["format_name"] != ""
	for _, stream := range streams {
		codec := workerMetadataOptional(stream["codec_name"])
		if stream["codec_type"] == "audio" && stream["codec_name"] != "unknown" {
			var profile *float64
			if stream["codec_name"] == "aac" {
				profile = workerMetadataEnum(stream["profile"], workerMetadataAac)
			}
			out.AudioStreams = append(out.AudioStreams, ports.WorkerMetadataAudioStream{Index: workerMetadataInt(stream["index"]), CodecName: codec, Profile: profile, Bitrate: workerMetadataInt(stream["bit_rate"])})
			continue
		}
		if stream["codec_type"] != "video" || workerMetadataInt(stream["DISPOSITION:attached_pic"]) != 0 {
			continue
		}
		height, width := workerMetadataInt(stream["height"]), workerMetadataInt(stream["width"])
		if num, den, ok := workerMetadataRational(stream["display_aspect_ratio"], ":"); ok {
			width = math.Floor(height*num/den + 0.5)
		}
		var rate, base, duration *float64
		if num, den, ok := workerMetadataRational(stream["avg_frame_rate"], "/"); ok {
			value := num / den
			rate = &value
		} else if _, exists := stream["avg_frame_rate"]; !exists {
			if num, den, ok := workerMetadataRational(stream["r_frame_rate"], "/"); ok {
				value := num / den
				rate = &value
			}
		}
		if _, den, ok := workerMetadataRational(stream["time_base"], "/"); ok {
			base = &den
		}
		if value := workerMetadataFloat(stream["duration"]); value != 0 {
			duration = &value
		}
		var profile *float64
		switch stream["codec_name"] {
		case "h264":
			profile = workerMetadataEnum(stream["profile"], workerMetadataH264)
		case "h265", "hevc":
			profile = workerMetadataEnum(stream["profile"], workerMetadataHevc)
		case "av1":
			profile = workerMetadataEnum(stream["profile"], workerMetadataAv1)
		}
		if stream["codec_name"] == "h265" {
			codec = workerMetadataOptional("hevc")
		}
		frameCount := workerMetadataInt(stream["nb_frames"])
		if countFrames {
			frameCount = workerMetadataInt(stream["nb_read_packets"])
		}
		pixel := stream["pix_fmt"]
		if pixel == "" {
			pixel = "yuv420p"
		}
		out.VideoStreams = append(out.VideoStreams, ports.WorkerMetadataVideoStream{Index: workerMetadataInt(stream["index"]), Height: height, Width: width, CodecName: codec, Profile: profile, Level: workerMetadataNumber(stream["level"], true), FrameCount: frameCount, FrameRate: rate, Duration: duration, TimeBase: base, Rotation: workerMetadataInt(stream["rotation"]), Bitrate: workerMetadataInt(stream["bit_rate"]), PixelFormat: pixel, ColorPrimaries: workerMetadataColor(stream["color_primaries"], workerMetadataPrimaries), ColorMatrix: workerMetadataColor(stream["color_space"], workerMetadataMatrix), ColorTransfer: workerMetadataColor(stream["color_transfer"], workerMetadataTransfer), DvProfile: workerMetadataNumber(stream["dv_profile"], true), DvLevel: workerMetadataNumber(stream["dv_level"], true), DvBlSignalCompatibilityID: workerMetadataNumber(stream["dv_bl_signal_compatibility_id"], true)})
	}
	return out, nil
}

// workerMetadataPacket 保存一行真实packet时间戳/时长；discard包不进入CFR，但仍计入总时长与关键帧累积。
type workerMetadataPacket struct{ pts, duration float64 }

// workerMetadataCFR 移植原FFmpeg-derived五分支输出帧规则；输入为本次非discard包，不修改调用方切片。
// SPDX-License-Identifier: LGPL-2.1-or-later；Copyright FFmpeg authors；沿原TS注明的ffmpeg_filter.c提交5c442458来源保留。
func workerMetadataCFR(packets []workerMetadataPacket, slots float64) float64 {
	packets = append([]workerMetadataPacket{}, packets...)
	sort.SliceStable(packets, func(i, j int) bool { return packets[i].pts < packets[j].pts })
	first, next, output := packets[0].pts, float64(0), float64(0)
	history := []float64{0, 0, 0}
	for _, packet := range packets {
		sync := (packet.pts - first) * slots
		duration := packet.duration * slots
		delta0 := sync - next
		delta := delta0 + duration
		if delta0 < 0 && delta > 0 {
			delta0 = 0
		}
		count, previous := float64(1), float64(0)
		if delta < -1.1 {
			count = 0
		} else if delta > 1.1 {
			count = math.Floor(delta + 0.5)
			if delta0 > 1.1 {
				previous = math.Floor(delta0 - 0.6 + 0.5)
			}
		}
		output += count
		next += count
		history[2], history[1], history[0] = history[1], history[0], previous
	}
	sort.Float64s(history)
	return output + history[1]
}

// ProbeWorkerMetadataPackets 在ctx下按原csv参数流式扫描实际包，保留时间线时长/CFR/关键帧语义，不解码整视频。
func (s *WorkerMetadataProbe) ProbeWorkerMetadataPackets(ctx context.Context, path string, index float64, timeBase, duration *float64) (*ports.WorkerMetadataPackets, error) {
	command := exec.CommandContext(ctx, s.binary, "-v", "error", "-select_streams", strconv.FormatFloat(index, 'f', -1, 64), "-show_entries", "packet=pts,duration,flags", "-of", "csv=p=0", path)
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr := &bytes.Buffer{}
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		return nil, err
	}
	out := &ports.WorkerMetadataPackets{KeyframePts: []float64{}, KeyframeAccDuration: []float64{}, KeyframeOwnDuration: []float64{}}
	packets := []workerMetadataPacket{}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		parts := strings.SplitN(scanner.Text(), ",", 3)
		if len(parts) != 3 || parts[2] == "" {
			continue
		}
		pts, span := workerMetadataNumber(parts[0], true), workerMetadataNumber(parts[1], true)
		if pts == nil || span == nil {
			continue
		}
		out.TotalDuration += *span
		if len(parts[2]) < 2 || parts[2][1] != 'D' {
			packets = append(packets, workerMetadataPacket{*pts, *span})
		}
		if parts[2][0] == 'K' {
			out.KeyframePts = append(out.KeyframePts, *pts)
			out.KeyframeAccDuration = append(out.KeyframeAccDuration, out.TotalDuration)
			out.KeyframeOwnDuration = append(out.KeyframeOwnDuration, *span)
		}
	}
	scanErr := scanner.Err()
	if scanErr != nil {
		_ = command.Process.Kill()
	}
	err = command.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if scanErr != nil {
		return nil, scanErr
	}
	if err != nil {
		return nil, fmt.Errorf("ffprobe failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if len(packets) == 0 {
		return nil, nil
	}
	if timeBase != nil && duration != nil && *timeBase != 0 && *duration > 0 {
		out.TotalDuration = math.Floor(*timeBase**duration + 0.5)
	}
	out.PacketCount = float64(len(packets))
	out.OutputFrames = math.Max(out.PacketCount, workerMetadataCFR(packets, out.PacketCount/out.TotalDuration))
	return out, nil
}
