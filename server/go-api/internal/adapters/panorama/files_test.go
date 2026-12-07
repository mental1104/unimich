package panorama

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// cacheReference 是冻结原worker实际执行的非秘密样本；不以手写预期覆盖原运行输出。
type cacheReference struct {
	SourceImage string `json:"sourceImage"`
	Key         string `json:"key"`
	Cases       []struct {
		Name             string               `json:"name"`
		Files            [][2]string          `json:"files"`
		HoldLock         bool                 `json:"holdLock"`
		ExpectedPreview  domain.PanoramaState `json:"expectedPreview"`
		ExpectedStream   domain.PanoramaState `json:"expectedStream"`
		ExpectedStatus   json.RawMessage      `json:"expectedStatus"`
		ExpectedPlaylist *string              `json:"expectedPlaylist"`
	} `json:"cases"`
	Fingerprints []struct {
		Input []json.RawMessage `json:"input"`
		Key   string            `json:"key"`
	} `json:"fingerprints"`
	Touch struct {
		Before       float64 `json:"mtimeBeforeMs"`
		After        float64 `json:"mtimeAfterMs"`
		AtimeChanged bool    `json:"atimeChanged"`
	} `json:"touch"`
}

// reference 读取固定原worker镜像的样本并核对来源；缺失参考文件直接失败，不跳过组件检查。
func reference(t *testing.T) cacheReference {
	t.Helper()
	raw, e := os.ReadFile("testdata/original-cache-reference.json")
	if e != nil {
		t.Fatal(e)
	}
	var v cacheReference
	if e = json.Unmarshal(raw, &v); e != nil {
		t.Fatal(e)
	}
	if v.SourceImage != "sha256:cbcc339d27998713a88421c80824bdb2b8e91f8a7966f326c1c9c3d301ceb754" || len(v.Cases) != 18 || len(v.Fingerprints) != 4 {
		t.Fatal("frozen reference identity mismatch")
	}
	return v
}

// TestOriginalPanoramaCacheStates 用真实临时文件和内核锁对照原版18种状态，不运行编码器或读取私人素材。
func TestOriginalPanoramaCacheStates(t *testing.T) {
	source := reference(t)
	for _, item := range source.Cases {
		t.Run(item.Name, func(t *testing.T) {
			root := t.TempDir()
			files := NewFiles(root)
			p := domain.PanoramaReference{Root: root, Key: source.Key, Input: "/synthetic-not-opened.insv"}
			for _, entry := range item.Files {
				relative := filepath.Clean(entry[0])
				if filepath.IsAbs(relative) || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
					t.Fatal("invalid owned fixture path")
				}
				name := filepath.Join(root, relative)
				if e := os.MkdirAll(filepath.Dir(name), 0777); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(name, []byte(entry[1]), 0600); e != nil {
					t.Fatal(e)
				}
			}
			if item.HoldLock {
				lock, e := os.OpenFile(filepath.Join(root, "render.lock"), os.O_CREATE|os.O_RDWR, 0666)
				if e != nil {
					t.Fatal(e)
				}
				t.Cleanup(func() { _ = lock.Close() })
				if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
					t.Fatal(e)
				}
			}
			got, e := files.Inspect(context.Background(), p)
			if e != nil || got != item.ExpectedPreview {
				t.Fatalf("preview got %s want %s error %v", got, item.ExpectedPreview, e)
			}
			stream, e := files.InspectStream(context.Background(), p)
			if e != nil || stream != item.ExpectedStream {
				t.Fatalf("stream got %s want %s error %v", stream, item.ExpectedStream, e)
			}
			status, e := files.StreamStatus(context.Background(), p)
			if e != nil {
				t.Fatal(e)
			}
			raw, e := json.Marshal(status)
			if e != nil {
				t.Fatal(e)
			}
			var actual, expected any
			if e = json.Unmarshal(raw, &actual); e != nil {
				t.Fatal(e)
			}
			if e = json.Unmarshal(item.ExpectedStatus, &expected); e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(actual, expected) {
				t.Fatalf("status got %s want %s", raw, item.ExpectedStatus)
			}
			if item.ExpectedPlaylist != nil {
				playlist, e := files.Playlist(context.Background(), p, "master.m3u8")
				if e != nil || playlist != *item.ExpectedPlaylist {
					t.Fatalf("committed playlist mismatch got %q want %q error %v", playlist, *item.ExpectedPlaylist, e)
				}
			}
		})
	}
}

// TestOriginalPanoramaFingerprint 保留原Node数组序列化与大数/小数/Unicode路径的摘要，不由Go实现生成预期。
func TestOriginalPanoramaFingerprint(t *testing.T) {
	for n, v := range reference(t).Fingerprints {
		var id, input, version string
		var size, mtime float64
		if len(v.Input) != 5 {
			t.Fatal("invalid reference fields")
		}
		targets := []any{&id, &input, &size, &mtime, &version}
		for i, target := range targets {
			if e := json.Unmarshal(v.Input[i], target); e != nil {
				t.Fatal(e)
			}
		}
		got, e := fingerprint(id, input, size, mtime, version)
		if e != nil || got != v.Key {
			t.Fatalf("fingerprint %d got %s want %s error %v", n, got, v.Key, e)
		}
	}
}

// TestPanoramaCacheIO 检查源文件只读、版本失效、允许文件名、Date精度续期与取消；不写入任何部署目录。
func TestPanoramaCacheIO(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "1970.insv")
	data := []byte("synthetic source, never decoded")
	if e := os.WriteFile(source, data, 0600); e != nil {
		t.Fatal(e)
	}
	stamp := time.Unix(86400, 123456000)
	if e := os.Chtimes(source, stamp, stamp); e != nil {
		t.Fatal(e)
	}
	files := NewFiles(filepath.Join(root, "cache"))
	p, e := files.Locate(context.Background(), "00000000-0000-4000-8000-000000000001", source, "")
	if e != nil {
		t.Fatal(e)
	}
	other, e := files.Locate(context.Background(), "00000000-0000-4000-8000-000000000001", source, StreamVersion)
	if e != nil || p.Key == other.Key {
		t.Fatal("format version did not invalidate source key")
	}
	before, e := os.Stat(source)
	if e != nil {
		t.Fatal(e)
	}
	if !before.ModTime().Equal(stamp) {
		t.Fatal("locate changed original mtime")
	}
	if _, e = os.Stat(p.Root); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("locate created cache directory")
	}
	for _, name := range []string{"master.m3u8", "low.m3u8", "medium-000001.ts", "high-999999.ts"} {
		if _, e := files.StreamFile(p, name); e != nil {
			t.Fatal(e)
		}
	}
	for _, name := range []string{"../master.m3u8", "high-1.ts", "master.m3u8.tmp", "high-000001.ts/other", "/etc/passwd", ".batch/master.m3u8"} {
		if _, e := files.StreamFile(p, name); e == nil {
			t.Fatalf("unsafe filename accepted: %q", name)
		}
	}
	if e = os.MkdirAll(p.Root, 0777); e != nil {
		t.Fatal(e)
	}
	output, e := files.Output(p)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(output, []byte("synthetic output"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Chtimes(output, stamp, stamp); e != nil {
		t.Fatal(e)
	}
	if e = files.Touch(context.Background(), p); e != nil {
		t.Fatal(e)
	}
	info, e := os.Stat(output)
	if e != nil {
		t.Fatal(e)
	}
	access := info.Sys().(*syscall.Stat_t)
	if access.Atim.Sec <= stamp.Unix() || access.Atim.Nsec%1000000 != 0 {
		t.Fatal("cache access renewal did not retain original Date precision")
	}
	want := reference(t).Touch
	if !want.AtimeChanged || float64(info.ModTime().UnixNano())/1e6 != want.After {
		t.Fatalf("Date precision mismatch got %v want %v", info.ModTime(), want.After)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = files.Locate(ctx, "id", filepath.Join(root, "missing"), ""); !errors.Is(e, context.Canceled) {
		t.Fatal("cancellation did not stop locate")
	}
	if _, e = files.Inspect(ctx, p); !errors.Is(e, context.Canceled) {
		t.Fatal("cancellation did not stop inspect")
	}
	p.Key = "../outside"
	if _, e = files.Output(p); e == nil {
		t.Fatal("invalid cache key accepted")
	}
	actual, e := os.ReadFile(source)
	if e != nil || !reflect.DeepEqual(actual, data) {
		t.Fatal("cache operation changed source bytes")
	}
	after, e := os.Stat(source)
	if e != nil || !after.ModTime().Equal(stamp) {
		t.Fatal("cache operation changed source mtime")
	}
}
