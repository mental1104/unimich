package panorama

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// streamTool 是独立测试子进程中的媒体协议替身，只写本轮TempDir，不能用于正式API。
// 返回退出码；真实FFmpeg/SDK/GPU内容与性能不由这些合成文件证明。
func streamTool(mode, root string) int {
	if strings.HasPrefix(filepath.Base(os.Args[0]), "ld-linux-") {
		if mode == "stream-shader-failure" {
			return 2
		}
		if len(os.Args) != 9 || os.Args[4] != "--shader" || !strings.HasPrefix(os.Args[6], root+string(os.PathSeparator)) {
			return 3
		}
		if os.WriteFile(os.Args[6], []byte("synthetic shader"), 0600) != nil {
			return 4
		}
		return 0
	}
	if filepath.Base(os.Args[0]) == "ffmpeg-fixture" || filepath.Base(os.Args[0]) == "ffmpeg" {
		if mode == "stream-block" {
			if os.WriteFile(filepath.Join(root, "encoding-started"), nil, 0600) != nil {
				return 5
			}
			time.Sleep(time.Minute)
			return 0
		}
		// option 只读取原参数数组的固定选项，不接受shell或任意文件输出指令。
		option := func(name string) string {
			for i, v := range os.Args {
				if v == name && i+1 < len(os.Args) {
					return os.Args[i+1]
				}
			}
			return ""
		}
		seconds, e := strconv.ParseFloat(option("-t"), 64)
		if e != nil || seconds <= 0 {
			return 6
		}
		segment, e := strconv.Atoi(option("-start_number"))
		if e != nil {
			return 7
		}
		dir := filepath.Dir(os.Args[len(os.Args)-1])
		if !strings.HasPrefix(dir, root+string(os.PathSeparator)) {
			return 8
		}
		for _, name := range []string{"low", "medium", "high"} {
			duration := seconds
			if mode == "stream-short-window" {
				duration = math.Max(0.1, seconds-1)
			}
			if mode == "stream-unaligned" && name == "medium" {
				duration -= 0.05
			}
			var playlist strings.Builder
			playlist.WriteString("#EXTM3U\n")
			remaining := duration
			index := segment
			for remaining > 0.000001 {
				length := math.Min(2, remaining)
				file := fmt.Sprintf("%s-%06d.ts", name, index)
				playlist.WriteString("#EXTINF:" + strconv.FormatFloat(length, 'f', 6, 64) + ",\n" + file + "\n")
				content := []byte("synthetic " + file)
				if mode == "stream-empty-segment" && name == "medium" && index == segment {
					content = nil
				}
				if e := os.WriteFile(filepath.Join(dir, file), content, 0600); e != nil {
					return 9
				}
				remaining -= length
				index++
			}
			if mode != "stream-missing-endlist" {
				playlist.WriteString("#EXT-X-ENDLIST\n")
			}
			if e := os.WriteFile(filepath.Join(dir, name+".m3u8"), []byte(playlist.String()), 0600); e != nil {
				return 10
			}
		}
		if e := os.WriteFile(filepath.Join(dir, "master.m3u8"), []byte("#EXTM3U\nlow.m3u8\nmedium.m3u8\nhigh.m3u8\n"), 0600); e != nil {
			return 11
		}
		return 0
	}
	fmt.Print(`{"streams":[{"codec_type":"video","width":32,"height":32,"avg_frame_rate":"30/1","start_time":"0"},{"codec_type":"video","width":32,"height":32,"avg_frame_rate":"30/1","start_time":"0"}],"format":{"duration":"25"}}`)
	return 0
}

// streamFixture 只在本轮临时根目录安装独立测试工具，返回真实文件引用和子进程配置。
func streamFixture(t *testing.T) (*Files, domain.PanoramaReference, Tools, string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("UNIMICH_PANORAMA_TEST_ROOT", root)
	t.Setenv("UNIMICH_PANORAMA_TEST_TOOL", "stream-success")
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	sdk := filepath.Join(root, "sdk")
	if e = os.MkdirAll(filepath.Join(sdk, "lib"), 0777); e != nil {
		t.Fatal(e)
	}
	loader := filepath.Join(sdk, "lib/ld-linux-x86-64.so.2")
	encoder := filepath.Join(root, "ffmpeg-fixture")
	for _, p := range []string{loader, encoder} {
		if e = os.Symlink(exe, p); e != nil {
			t.Fatal(e)
		}
	}
	cache := filepath.Join(root, "cache")
	if e = os.Mkdir(cache, 0777); e != nil {
		t.Fatal(e)
	}
	input := filepath.Join(root, "1970.insv")
	if e = os.WriteFile(input, []byte("synthetic source"), 0600); e != nil {
		t.Fatal(e)
	}
	p := domain.PanoramaReference{Root: cache, Key: strings.Repeat("c", 64), Input: input}
	return NewFiles(cache), p, Tools{Probe: exe, Encoder: encoder, SDK: sdk}, root
}

// TestOriginalStreamArguments 对照冻结原Node实际函数的整片/窗口/音轨/设备参数，以及toFixed中点规则。
func TestOriginalStreamArguments(t *testing.T) {
	raw, e := os.ReadFile("testdata/original-stream-reference.json")
	if e != nil {
		t.Fatal(e)
	}
	var ref struct {
		SourceImage string                   `json:"sourceImage"`
		Reference   domain.PanoramaReference `json:"reference"`
		Cases       []struct {
			Audio  bool
			Window *Window
			Device string
			Frames float64
			Args   []string
		}
		Numeric []struct {
			Text, Kind   string
			Value        *float64
			NegativeZero bool
		}
		Fixed []struct {
			Value float64
			Text  string
		}
	}
	if e = json.Unmarshal(raw, &ref); e != nil {
		t.Fatal(e)
	}
	if ref.SourceImage != "sha256:cbcc339d27998713a88421c80824bdb2b8e91f8a7966f326c1c9c3d301ceb754" || len(ref.Cases) != 7 {
		t.Fatal("original reference mismatch")
	}
	for n, item := range ref.Cases {
		got, e := StreamArguments(ref.Reference, item.Frames, item.Audio, item.Window, item.Device)
		if e != nil || !reflect.DeepEqual(got, item.Args) {
			t.Fatalf("arguments case %d differs: got %v want %v error %v", n, got, item.Args, e)
		}
	}
	for _, item := range ref.Fixed {
		if got := fixedSeconds(item.Value); got != item.Text {
			t.Fatalf("fixed %v got %s want %s", item.Value, got, item.Text)
		}
	}
	for _, item := range ref.Numeric {
		value := number(item.Text)
		switch item.Kind {
		case "nan":
			if !math.IsNaN(value) {
				t.Fatalf("expected NaN for %q", item.Text)
			}
		case "infinite":
			if !math.IsInf(value, 0) {
				t.Fatalf("expected infinite %q", item.Text)
			}
		default:
			if item.Value == nil || value != *item.Value || value == 0 && math.Signbit(value) != item.NegativeZero {
				t.Fatalf("number differs %q", item.Text)
			}
		}
	}
	if !math.IsNaN(probeNumber(nil)) || probeNumber(json.RawMessage("null")) != 0 || probeNumber(json.RawMessage(`""`)) != 0 {
		t.Fatal("missing/null/empty probe start differ")
	}
}

// TestStreamCheckpointLifecycle 验证真实子进程输出经过三档校验才发布、旧窗口在失败/取消后保留、重试和最终完成。
func TestStreamCheckpointLifecycle(t *testing.T) {
	f, p, tools, root := streamFixture(t)
	var notify bytes.Buffer
	if e := f.RenderStream(context.Background(), p, tools, "", &notify); e != nil {
		t.Fatal(e)
	}
	if notify.String() != "STARTED\n" {
		t.Fatal("start confirmation missing")
	}
	r := metadata(p)
	if r == nil || r.Manifest == nil || *r.Manifest != 6 || r.GeneratedSeconds == nil || *r.GeneratedSeconds != 12 || r.Complete {
		t.Fatal("first checkpoint not published")
	}
	first, e := f.Playlist(context.Background(), p, "low.m3u8")
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(first, "#EXT-X-ENDLIST") {
		t.Fatal("partial stream marked complete")
	}
	t.Setenv("UNIMICH_PANORAMA_TEST_TOOL", "stream-short-window")
	notify.Reset()
	if e = f.RenderStream(context.Background(), p, tools, "", &notify); e == nil {
		t.Fatal("incomplete window published")
	}
	r = metadata(p)
	if r == nil || r.State != domain.PanoramaFailed || r.Manifest == nil || *r.Manifest != 6 {
		t.Fatal("failed batch lost checkpoint")
	}
	same, e := f.Playlist(context.Background(), p, "low.m3u8")
	if e != nil || same != first {
		t.Fatal("failed batch changed public playlist")
	}
	state, e := f.InspectStream(context.Background(), p)
	if e != nil || state != domain.PanoramaReady {
		t.Fatal("committed first window stopped playing")
	}
	t.Setenv("UNIMICH_PANORAMA_TEST_TOOL", "stream-block")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.RenderStream(ctx, p, tools, "", &bytes.Buffer{}) }()
	until := time.Now().Add(5 * time.Second)
	for {
		if _, e = os.Stat(filepath.Join(root, "encoding-started")); e == nil {
			break
		}
		if time.Now().After(until) {
			cancel()
			<-done
			t.Fatal("encoder did not start")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case e = <-done:
		if e == nil {
			t.Fatal("cancelled encoder succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("encoder cancellation did not settle")
	}
	r = metadata(p)
	if r == nil || r.Manifest == nil || *r.Manifest != 6 || r.State != domain.PanoramaProcessing {
		t.Fatal("cancelled batch published new checkpoint or false terminal state")
	}
	same, e = f.Playlist(context.Background(), p, "low.m3u8")
	if e != nil || same != first {
		t.Fatal("cancelled batch changed public playlist")
	}
	t.Setenv("UNIMICH_PANORAMA_TEST_TOOL", "stream-success")
	for _, want := range []int64{12, 13} {
		notify.Reset()
		if e = f.RenderStream(context.Background(), p, tools, "", &notify); e != nil {
			t.Fatal(e)
		}
		r = metadata(p)
		if r == nil || r.Manifest == nil || *r.Manifest != want {
			t.Fatalf("retry checkpoint wanted %d", want)
		}
	}
	if !r.Complete || r.GeneratedSeconds == nil || *r.GeneratedSeconds != 25 || r.Failures == nil || *r.Failures != 0 {
		t.Fatal("final duration/completion/retry reset differs")
	}
	last, e := f.Playlist(context.Background(), p, "low.m3u8")
	if e != nil || !strings.Contains(last, "#EXT-X-ENDLIST") || strings.Count(last, "#EXT-X-DISCONTINUITY") != 2 {
		t.Fatal("checkpoint continuation playlist invalid")
	}
	notify.Reset()
	if e = f.RenderStream(context.Background(), p, Tools{}, "", &notify); e != nil || notify.String() != "CACHED\n" {
		t.Fatal("complete cache invoked renderer")
	}
	if _, e = os.Stat(filepath.Join(directory(p), ".batch")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("completed batch staging retained")
	}
	raw, e := os.ReadFile(p.Input)
	if e != nil || string(raw) != "synthetic source" {
		t.Fatal("stream generation modified input")
	}
}

// TestStreamInvalidBatch 拒绝SDK失败、缺少结束标记、空TS或三档不齐，不发布任何新manifest。
func TestStreamInvalidBatch(t *testing.T) {
	for _, mode := range []string{"stream-shader-failure", "stream-missing-endlist", "stream-empty-segment", "stream-unaligned"} {
		t.Run(mode, func(t *testing.T) {
			f, p, tools, _ := streamFixture(t)
			t.Setenv("UNIMICH_PANORAMA_TEST_TOOL", mode)
			if e := f.RenderStream(context.Background(), p, tools, "", &bytes.Buffer{}); e == nil {
				t.Fatal("invalid batch accepted")
			}
			r := metadata(p)
			if r == nil || r.State != domain.PanoramaFailed || r.Manifest != nil {
				t.Fatal("invalid batch published manifest")
			}
		})
	}
}
