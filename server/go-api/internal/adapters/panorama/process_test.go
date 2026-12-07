package panorama

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// processTool 在独立测试子进程复现确认/退出协议；返回值与旧flock保留的75繁忙码一致。
func processTool(mode, root string) int {
	switch mode {
	case "ack-hold":
		file, e := os.OpenFile(filepath.Join(root, "render.lock"), os.O_CREATE|os.O_RDWR, 0666)
		if e != nil {
			return 4
		}
		defer file.Close()
		if syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			return 5
		}
		_, _ = os.Stdout.WriteString("LOCKED")
		time.Sleep(500 * time.Millisecond)
	case "ack-started":
		_, _ = os.Stdout.WriteString("STA")
		time.Sleep(time.Millisecond)
		_, _ = os.Stdout.WriteString("RTED\n")
	case "ack-cached":
		_, _ = os.Stdout.WriteString("CACHED\n")
	case "ack-busy":
		return 75
	case "ack-failed":
		return 2
	case "ack-late":
		time.Sleep(100 * time.Millisecond)
		_, _ = os.Stdout.WriteString("STARTED\n")
		if os.WriteFile(filepath.Join(root, "child-finished"), nil, 0600) != nil {
			return 3
		}
	}
	return 0
}

// TestProcessStartProtocol 验证跨块确认、退出码、已存在缓存及锁竞争，不依赖同进程假返回值。
func TestProcessStartProtocol(t *testing.T) {
	for _, item := range []struct {
		Mode  string
		Want  domain.PanoramaState
		Fails bool
	}{{"ack-started", domain.PanoramaProcessing, false}, {"ack-cached", domain.PanoramaReady, false}, {"ack-zero", domain.PanoramaReady, false}, {"ack-busy", "busy", false}, {"ack-failed", "", true}} {
		t.Run(item.Mode, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("UNIMICH_PANORAMA_TEST_TOOL", item.Mode)
			t.Setenv("UNIMICH_PANORAMA_TEST_ROOT", root)
			exe, e := os.Executable()
			if e != nil {
				t.Fatal(e)
			}
			f := NewFiles(root)
			p := domain.PanoramaReference{Root: root, Key: strings.Repeat("d", 64), Input: "/synthetic-not-read.insv"}
			state, e := f.Start(context.Background(), p, "mp4", 0, exe)
			if (e != nil) != item.Fails || state != item.Want {
				t.Fatalf("start got %s want %s error %v", state, item.Want, e)
			}
		})
	}
	t.Run("processing-does-not-start", func(t *testing.T) {
		root := t.TempDir()
		f := NewFiles(root)
		p := domain.PanoramaReference{Root: root, Key: strings.Repeat("e", 64), Input: "/not-read"}
		lock, e := os.OpenFile(filepath.Join(root, "render.lock"), os.O_CREATE|os.O_RDWR, 0666)
		if e != nil {
			t.Fatal(e)
		}
		defer lock.Close()
		if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
			t.Fatal(e)
		}
		if e = writeAtomic(context.Background(), filepath.Join(root, "active.json"), stateRecord{p.Key, domain.PanoramaProcessing}); e != nil {
			t.Fatal(e)
		}
		state, e := f.Start(context.Background(), p, "mp4", 0, "/missing-worker-must-not-run")
		if e != nil || state != domain.PanoramaProcessing {
			t.Fatal("active job not reused")
		}
	})
	t.Run("request-cancel-keeps-child", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("UNIMICH_PANORAMA_TEST_TOOL", "ack-late")
		t.Setenv("UNIMICH_PANORAMA_TEST_ROOT", root)
		exe, e := os.Executable()
		if e != nil {
			t.Fatal(e)
		}
		f := NewFiles(root)
		p := domain.PanoramaReference{Root: root, Key: strings.Repeat("f", 64), Input: "/not-read"}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()
		_, e = f.Start(ctx, p, "mp4", 0, exe)
		if !errors.Is(e, context.DeadlineExceeded) {
			t.Fatal("request did not stop waiting")
		}
		until := time.Now().Add(2 * time.Second)
		for {
			if _, e = os.Stat(filepath.Join(root, "child-finished")); e == nil {
				break
			}
			if time.Now().After(until) {
				t.Fatal("started child was cancelled with HTTP request")
			}
			time.Sleep(time.Millisecond)
		}
	})
}
