package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// workerVersionFixture 只为本轮合成逻辑路径提供固定版本；其他路径保持旧文件行为。
type workerVersionFixture struct {
	path    string
	version *domain.ContentPathVersion
}

// ContentForPath 在 ctx 下查找 path，返回借用的测试版本，不访问真实数据库。
func (s workerVersionFixture) ContentForPath(ctx context.Context, path string) (*domain.ContentPathVersion, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if path == s.path {
		return s.version, nil
	}
	return nil, nil
}

// TestWorkerContentOriginalVersions 验证缺失逻辑路径仍能恢复精确版本供原生工具读取，且元数据版本隔离。
// t 仅使用冻结合成 JPEG/PNG/HEIC 及整文件夹具；工具修改临时副本不能污染共享代表文件。
func TestWorkerContentOriginalVersions(t *testing.T) {
	var fixture struct {
		Cases []struct{ Source, Restored, Error string }
	}
	raw, err := os.ReadFile("../../domain/testdata/backup-image.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	pairs := [][2][]byte{{[]byte("opaque whole-file photo"), []byte("opaque whole-file photo")}}
	for _, sample := range fixture.Cases {
		if sample.Error != "" || sample.Restored == "" {
			continue
		}
		left, _ := base64.StdEncoding.DecodeString(sample.Source)
		right, _ := base64.StdEncoding.DecodeString(sample.Restored)
		pairs = append(pairs, [2][]byte{left, right})
	}
	for _, pair := range pairs {
		root := t.TempDir()
		t.Setenv("TMPDIR", t.TempDir())
		files, err := NewMediaFiles(root, nil)
		if err != nil {
			t.Fatal(err)
		}
		objects, err := NewContentFiles(root)
		if err != nil {
			t.Fatal(err)
		}
		source := filepath.Join(root, "representative")
		if err = os.WriteFile(source, pair[0], 0600); err != nil {
			t.Fatal(err)
		}
		representative, err := domain.InspectContent(pair[0])
		if err != nil {
			t.Fatal(err)
		}
		logical, err := domain.InspectContent(pair[1])
		if err != nil {
			t.Fatal(err)
		}
		objectPath, err := objects.Publish(context.Background(), source, representative)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, "missing-original.HEIC")
		modified := time.Unix(1234567890, 0)
		version := &domain.ContentPathVersion{Binding: domain.ContentBinding{Object: domain.ContentObject{Path: objectPath, State: "ready", Evidence: representative}, Evidence: logical}, ModifiedAt: modified}
		files.UseContentReader(workerVersionFixture{path: path, version: version}, objects)
		resolved, cleanup, err := files.ResolveWorkerContentOriginal(context.Background(), path)
		if err != nil {
			t.Fatal(err)
		}
		actual, err := os.ReadFile(resolved)
		if err != nil || !bytes.Equal(actual, pair[1]) {
			t.Fatal("Worker read representative instead of logical version")
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.ModTime().Equal(modified) || filepath.Ext(resolved) != ".HEIC" {
			t.Fatal("Worker original lost time or extension")
		}
		if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("Resolver recreated or overwrote logical source")
		}
		if err = os.WriteFile(resolved, []byte("tool modification"), 0600); err != nil {
			t.Fatal(err)
		}
		protected, err := os.ReadFile(objectPath)
		if err != nil || !bytes.Equal(protected, pair[0]) {
			t.Fatal("Worker tool modified shared object")
		}
		if err = cleanup(); err != nil {
			t.Fatal(err)
		}
		if _, err = os.Stat(resolved); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("Worker temporary file leaked")
		}
		entries, err := os.ReadDir(os.Getenv("TMPDIR"))
		if err != nil || len(entries) != 0 {
			t.Fatal("Version recovery temporary directory leaked")
		}
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		if _, _, err = files.ResolveWorkerContentOriginal(canceled, path); !errors.Is(err, context.Canceled) {
			t.Fatal("Canceled original resolution succeeded")
		}
		legacy, release, err := files.ResolveWorkerContentOriginal(context.Background(), source)
		if err != nil || legacy != source || release == nil {
			t.Fatal("Legacy original path changed")
		}
		if err = release(); err != nil {
			t.Fatal(err)
		}
		_ = files.Close()
		_ = objects.Close()
	}
}
