package panorama

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TestMain 仅在独立测试子进程模式模拟ffprobe/SDK边界；正式API二进制不包含此工具。
// parent测试通过真实exec及固定参数驱动组件，既不调用渲染器内部方法造返回值，也不声明真实SDK/GPU已验证。
func TestMain(m *testing.M) {
	mode := os.Getenv("UNIMICH_PANORAMA_TEST_TOOL")
	if mode == "" {
		os.Exit(m.Run())
	}
	root := os.Getenv("UNIMICH_PANORAMA_TEST_ROOT")
	if root == "" {
		os.Exit(3)
	}
	if strings.HasPrefix(mode, "ack-") {
		os.Exit(processTool(mode, root))
	}
	if strings.HasPrefix(mode, "stream-") {
		os.Exit(streamTool(mode, root))
	}
	if strings.HasPrefix(filepath.Base(os.Args[0]), "ld-linux-") {
		if mode == "export-failure" {
			fmt.Fprint(os.Stderr, "synthetic exporter failed")
			os.Exit(2)
		}
		if len(os.Args) != 9 || os.Args[1] != "--library-path" || os.Args[6] != "1920" || os.Args[7] != "960" || os.Args[8] != "3" || !strings.HasPrefix(os.Args[5], root+string(os.PathSeparator)) {
			os.Exit(4)
		}
		if e := os.WriteFile(os.Args[5], []byte("synthetic exported bytes"), 0600); e != nil {
			os.Exit(5)
		}
		os.Exit(0)
	}
	if mode == "probe-overflow" {
		fmt.Print(strings.Repeat("x", 65537))
		os.Exit(0)
	}
	if mode == "invalid-layout" {
		fmt.Print(`{"streams":[{"codec_type":"video","width":32,"height":32}],"format":{"duration":"2"}}`)
		os.Exit(0)
	}
	if strings.HasSuffix(os.Args[len(os.Args)-1], ".partial.mp4") {
		width := 1920
		if mode == "invalid-output" {
			width = 16
		}
		fmt.Printf(`{"streams":[{"width":%d,"height":960}],"format":{"duration":"2"}}`, width)
	} else {
		fmt.Print(`{"streams":[{"codec_type":"video","width":32,"height":32},{"codec_type":"video","width":32,"height":32}],"format":{"duration":"2"}}`)
	}
	os.Exit(0)
}

// TestRenderMP4Lifecycle 以独立媒体协议工具验证STARTED、校验后原子发布、缓存复用及失败清理。
// 所有源与缓存位于本轮TempDir，媒体字节为合成占位，实际全景内容/硬件仍须另行验收。
func TestRenderMP4Lifecycle(t *testing.T) {
	for _, mode := range []string{"success", "invalid-layout", "export-failure", "invalid-output", "probe-overflow"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("UNIMICH_PANORAMA_TEST_TOOL", mode)
			t.Setenv("UNIMICH_PANORAMA_TEST_ROOT", root)
			exe, e := os.Executable()
			if e != nil {
				t.Fatal(e)
			}
			sdk := filepath.Join(root, "sdk")
			if e = os.MkdirAll(filepath.Join(sdk, "lib"), 0777); e != nil {
				t.Fatal(e)
			}
			if e = os.Symlink(exe, filepath.Join(sdk, "lib/ld-linux-x86-64.so.2")); e != nil {
				t.Fatal(e)
			}
			source := filepath.Join(root, "1970.insv")
			if e = os.WriteFile(source, []byte("synthetic input"), 0600); e != nil {
				t.Fatal(e)
			}
			cache := filepath.Join(root, "cache")
			if e = os.Mkdir(cache, 0777); e != nil {
				t.Fatal(e)
			}
			lock, e := os.OpenFile(filepath.Join(cache, "render.lock"), os.O_CREATE|os.O_RDWR, 0666)
			if e != nil {
				t.Fatal(e)
			}
			defer lock.Close()
			if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
				t.Fatal(e)
			}
			files := NewFiles(cache)
			p := domain.PanoramaReference{Root: cache, Key: strings.Repeat("b", 64), Input: source}
			var notify bytes.Buffer
			e = files.RenderMP4(context.Background(), p, Tools{Probe: exe, SDK: sdk}, &notify)
			if notify.String() != "STARTED\n" {
				t.Fatalf("unexpected start confirmation %q", notify.String())
			}
			output, _ := files.Output(p)
			if mode == "success" {
				if e != nil {
					t.Fatal(e)
				}
				raw, e := os.ReadFile(output)
				if e != nil || string(raw) != "synthetic exported bytes" {
					t.Fatal("validated output not published")
				}
				state, e := files.Inspect(context.Background(), p)
				if e != nil || state != domain.PanoramaReady {
					t.Fatal("published output not ready")
				}
				notify.Reset()
				if e = files.RenderMP4(context.Background(), p, Tools{}, &notify); e != nil || notify.String() != "CACHED\n" {
					t.Fatal("cache reuse invoked missing tool")
				}
			} else {
				if e == nil {
					t.Fatal("invalid media path succeeded")
				}
				if _, e = os.Stat(output); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("failed output published")
				}
				record := readState(filepath.Join(cache, p.Key+".json"))
				if record == nil || record.State != domain.PanoramaFailed {
					t.Fatal("failure state missing")
				}
				raw, e := os.ReadFile(filepath.Join(cache, p.Key+".error.json"))
				if e != nil {
					t.Fatal(e)
				}
				if bytes.Contains(raw, []byte(source)) {
					t.Fatal("private input leaked into failure record")
				}
				var failure struct {
					Stage string `json:"stage"`
				}
				if e = json.Unmarshal(raw, &failure); e != nil {
					t.Fatal(e)
				}
				want := "probe"
				if mode == "export-failure" {
					want = "stitch"
				}
				if mode == "invalid-output" {
					want = "verify"
				}
				if failure.Stage != want {
					t.Fatalf("failure stage got %s want %s", failure.Stage, want)
				}
			}
			entries, e := os.ReadDir(cache)
			if e != nil {
				t.Fatal(e)
			}
			for _, entry := range entries {
				if strings.Contains(entry.Name(), ".partial.") || strings.HasSuffix(entry.Name(), ".tmp") {
					t.Fatal("finished attempt retained temporary output")
				}
			}
			raw, e := os.ReadFile(source)
			if e != nil || string(raw) != "synthetic input" {
				t.Fatal("renderer changed original bytes")
			}
		})
	}
}

// TestCacheBudgetCleanup 在真实临时目录验证精确回收边界：只删除过期派生缓存/中断半成品，不删除其他目录或新缓存。
func TestCacheBudgetCleanup(t *testing.T) {
	root := t.TempDir()
	old := time.Unix(86400, 0)
	oldMP4 := filepath.Join(root, strings.Repeat("a", 64)+".mp4")
	freshMP4 := filepath.Join(root, strings.Repeat("b", 64)+".mp4")
	partial := filepath.Join(root, strings.Repeat("c", 64)+".00000000-0000-4000-8000-000000000001.partial.mp4")
	for _, file := range []string{oldMP4, freshMP4, partial} {
		if e := os.WriteFile(file, []byte("synthetic"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.Chtimes(oldMP4, old, old); e != nil {
		t.Fatal(e)
	}
	expired := filepath.Join(root, strings.Repeat("d", 64)+".hls")
	unknown := filepath.Join(root, "unrelated-data")
	for _, dir := range []string{expired, unknown} {
		if e := os.Mkdir(dir, 0777); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(dir, ".access"), nil, 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.Chtimes(filepath.Join(dir, ".access"), old, old); e != nil {
			t.Fatal(e)
		}
	}
	if e := reserve(context.Background(), root); e != nil {
		t.Fatal(e)
	}
	for _, file := range []string{oldMP4, partial, expired} {
		if _, e := os.Stat(file); !errors.Is(e, os.ErrNotExist) {
			t.Fatalf("owned stale cache retained %s", filepath.Base(file))
		}
	}
	for _, file := range []string{freshMP4, unknown} {
		if _, e := os.Stat(file); e != nil {
			t.Fatal("fresh or unrelated content removed")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := reserve(ctx, root); !errors.Is(e, context.Canceled) {
		t.Fatal("cancelled cleanup continued")
	}
}
