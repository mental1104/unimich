package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

type span struct{ From, To int }
type cue struct {
	Confidence *float64 `json:"confidence,omitempty"`
	StartMS    int      `json:"startMs"`
	EndMS      int      `json:"endMs"`
	Text       string   `json:"text"`
}
type result struct {
	State    string `json:"state"`
	Language string `json:"language,omitempty"`
	Cues     []cue  `json:"cues,omitempty"`
	Device   string `json:"device"`
}

var badAudio = errors.New("audio extraction failed")
var invalid = errors.New("invalid inference result")
var detected = regexp.MustCompile(`Detected ([0-9]+) speech segments:`)
var segment = regexp.MustCompile(`Speech segment [0-9]+: start = ([0-9]+)\.00, end = ([0-9]+)\.00`)

func parseVAD(data []byte) ([]span, error) {
	count := detected.FindSubmatch(data)
	if count == nil {
		return nil, invalid
	}
	n, err := strconv.Atoi(string(count[1]))
	matches := segment.FindAllSubmatch(data, -1)
	if err != nil || len(matches) != n {
		return nil, invalid
	}
	var spans []span
	for _, m := range matches {
		a, _ := strconv.Atoi(string(m[1]))
		b, _ := strconv.Atoi(string(m[2]))
		if b <= a {
			return nil, invalid
		}
		spans = append(spans, span{a * 10, b * 10})
	}
	return spans, nil
}

// 保留原音轨时间轴。仅有音乐标记、低置信度或与人声区间不相交的文本不作为对白。
func captions(data []byte, voice []span, duration int) (result, error) {
	var doc struct {
		Result        struct{ Language string }
		Transcription []struct {
			Offsets span
			Text    string
			Tokens  []struct {
				Text string
				P    float64
			}
		}
	}
	if json.Unmarshal(data, &doc) != nil || doc.Transcription == nil || doc.Result.Language == "" {
		return result{}, invalid
	}
	r := result{State: "uncertain"}
	for _, s := range doc.Transcription {
		text := strings.Join(strings.Fields(s.Text), " ")
		if strings.HasPrefix(text, "[") && strings.HasSuffix(text, "]") || strings.HasPrefix(text, "(") && strings.HasSuffix(text, ")") || !strings.ContainsFunc(text, unicode.IsLetter) {
			continue
		}
		var confidence float64
		var count int
		for _, t := range s.Tokens {
			if !strings.HasPrefix(t.Text, "[_") {
				confidence += t.P
				count++
			}
		}
		if count == 0 || confidence/float64(count) < 0.5 {
			continue
		}
		start, end := max(s.Offsets.From, 0), min(s.Offsets.To, duration)
		if len(r.Cues) > 0 {
			start = max(start, r.Cues[len(r.Cues)-1].EndMS)
		}
		for _, v := range voice {
			if min(end, v.To)-max(start, v.From) >= 100 {
				// Whisper 有时把首句定位到文件起点。用首个匹配的人声段修正长静音，
				// 保留 100 毫秒预读，短停顿和跨多个人声段的字幕不截断。
				if v.From-start > 500 {
					start = v.From - 100
				}
				score := confidence / float64(count)
				r.Cues = append(r.Cues, cue{&score, start, end, text})
				break
			}
		}
	}
	if len(r.Cues) > 0 {
		r.State = "subtitles"
		r.Language = doc.Result.Language
	}
	return r, nil
}

func stamp(ms int) string {
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}
func (r result) srt() []byte {
	var b bytes.Buffer
	for i, c := range r.Cues {
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", i+1, stamp(c.StartMS), stamp(c.EndMS), c.Text)
	}
	return b.Bytes()
}

func recognize(ctx context.Context, dir, models string, gpu bool) (result, error) {
	wav := filepath.Join(dir, "audio.wav")
	out := filepath.Join(dir, "out")
	cmd := exec.CommandContext(ctx, "whisper-vad-speech-segments", "-np", "-t", "2", "-vm", filepath.Join(models, "vad.bin"), "-f", wav)
	data, err := cmd.Output()
	if err != nil {
		return result{}, err
	}
	spans, err := parseVAD(data)
	if err != nil {
		return result{}, err
	}
	if len(spans) == 0 {
		return result{State: "noSpeech"}, nil
	}
	args := []string{"-t", "2", "-m", filepath.Join(models, "turbo.bin"), "-l", "auto", "-mc", "0", "-bs", "1", "-bo", "1", "-nf", "-ojf", "-of", out, "-f", wav}
	if !gpu {
		args = append(args, "-ng")
	}
	cmd = exec.CommandContext(ctx, "whisper-cli", args...)
	var log bytes.Buffer
	cmd.Stderr = &log
	if cmd.Run() != nil || gpu && !bytes.Contains(log.Bytes(), []byte("using CUDA")) {
		return result{}, invalid
	}
	data, err = os.ReadFile(out + ".json")
	if err != nil {
		return result{}, err
	}
	info, err := os.Stat(wav)
	if err != nil {
		return result{}, err
	}
	return captions(data, spans, int((info.Size()-44)/32))
}

func audio(ctx context.Context, path, dir string) (bool, error) {
	probe, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file", "-select_streams", "a:0", "-show_entries", "stream=index", "-of", "csv=p=0", "-i", path).Output()
	if err != nil {
		return false, err
	}
	if len(bytes.TrimSpace(probe)) == 0 {
		return false, nil
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-xerror", "-protocol_whitelist", "file", "-i", path, "-map", "0:a:0", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", filepath.Join(dir, "audio.wav"))
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return true, ctx.Err()
		}
		return true, recoverAudio(ctx, path, filepath.Join(dir, "audio.wav"))
	}
	return true, nil
}

func windows(ctx context.Context) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.Setenv("PATH", filepath.Dir(exe)+";"+os.Getenv("PATH")); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "speech-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	f, err := os.Create(filepath.Join(dir, "audio.wav"))
	if err != nil {
		return err
	}
	_, err = io.Copy(f, os.Stdin)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return invalid
	}
	r, err := recognize(ctx, dir, "models", true)
	if err != nil {
		return err
	}
	r.Device = "cuda"
	return json.NewEncoder(os.Stdout).Encode(r)
}
