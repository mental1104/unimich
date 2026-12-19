package main

import (
	"context"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

type byteCount int64

func (c *byteCount) Write(b []byte) (int, error) { *c += byteCount(len(b)); return len(b), nil }

// 按 16 kHz 单声道 s16le 样本字节数限制缺失量，避免用大量补零掩盖解码失败。
func usableAudio(expected, raw, fixed int64) bool {
	if expected <= 0 || raw <= 0 || fixed <= 0 {
		return false
	}
	gap := min(expected/50, int64(16000))
	return raw >= expected-gap && raw <= expected+gap && fixed >= expected-min(gap, 1600) && fixed <= expected+min(gap, 1600)
}

// 严格路径失败后，仅接受时长可核对的音轨。原始解码只计数，按时间戳补齐的输出用于转写。
func recoverAudio(ctx context.Context, path, out string) error {
	probe, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file", "-select_streams", "a:0", "-show_entries", "stream=duration", "-of", "csv=p=0", "-i", path).Output()
	if err != nil {
		return err
	}
	seconds, err := strconv.ParseFloat(strings.TrimSpace(string(probe)), 64)
	if err != nil || !(seconds > 0 && seconds < float64(maxWave-65536)/32000) {
		return invalid
	}
	expected := int64(seconds * 32000)
	tmp := out + ".retry.wav"
	defer os.Remove(tmp)
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-max_error_rate", "0.02", "-protocol_whitelist", "file", "-i", path,
		"-filter_complex", "[0:a:0]asplit=2[raw][sync];[sync]aresample=16000:async=1:min_hard_comp=0.001:first_pts=0[fixed]",
		"-map", "[raw]", "-ac", "1", "-ar", "16000", "-f", "s16le", "pipe:1",
		"-map", "[fixed]", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", "-fs", strconv.FormatInt(expected+32768, 10), tmp)
	var raw byteCount
	cmd.Stdout = &raw
	if err = cmd.Run(); err != nil {
		return err
	}
	st, err := os.Stat(tmp)
	if err != nil {
		return err
	}
	// 用解复用后的实际样本数排除 WAV 头和元数据。
	data, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-select_streams", "a:0", "-show_entries", "stream=duration_ts", "-of", "csv=p=0", tmp).Output()
	if err != nil {
		return err
	}
	samples, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil || st.Size() >= expected+32768 || samples > maxWave/2 || samples <= 0 || !usableAudio(expected, int64(raw), samples*2) {
		return invalid
	}
	if err = os.Rename(tmp, out); err != nil {
		return err
	}
	log.Printf("audio recovered expected_ms=%d decoded_ms=%d output_ms=%d", expected/32, raw/32, samples/16)
	return nil
}
