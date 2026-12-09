package workerthumbnails

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestWorkerThumbnailRendererBridge 使用真实Go适配器调用C++命令，核对原全部47组文件并检查每任务raw文件回收。
// 这层额外覆盖Go编辑矩阵/参数传递，不把直接CLI一致冒充应用适配器已接线。
func TestWorkerThumbnailRendererBridge(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_THUMBNAILS_NATIVE_TEST") != "isolated" {
		t.Skip("isolated native fixture required")
	}
	var reference struct {
		ExiftoolPath string
		Cases        []struct {
			Name, Colorspace, Format string
			Size, DecodeSize, Tier   int
			Edits                    []domain.FaceEdit
		}
	}
	raw, err := os.ReadFile("/tmp/worker-thumbnails-native-reference.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	temporary := t.TempDir()
	renderer, err := NewRenderer("/tmp/unimich-profile-image", reference.ExiftoolPath, temporary)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	for i, c := range reference.Cases {
		func() {
			pixels, err := renderer.DecodeWorkerThumbnail(ctx, "/tmp/unimich-worker-thumbnails-native-fixture/"+c.Name+".bin", ports.WorkerThumbnailDecodeOptions{Colorspace: c.Colorspace, Size: c.DecodeSize})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := pixels.Release(); err != nil {
					t.Error(err)
				}
			}()
			output := filepath.Join(temporary, fmt.Sprintf("output-%d.%s", i, c.Format))
			_, err = renderer.RenderWorkerThumbnail(ctx, pixels, ports.WorkerThumbnailRenderOptions{Colorspace: c.Colorspace, Format: c.Format, Size: c.Size, Quality: 80, DecodingTier: c.Tier, Edits: c.Edits}, output)
			if err != nil {
				t.Fatal(err)
			}
			actual, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			expected, err := os.ReadFile(fmt.Sprintf("/tmp/unimich-worker-thumbnails-native-fixture/reference-%d.%s", i, c.Format))
			if err != nil {
				t.Fatal(err)
			}
			if sha256.Sum256(actual) != sha256.Sum256(expected) {
				t.Fatalf("Go renderer bridge %d encoded artifact mismatch", i)
			}
			if _, err = renderer.HashWorkerThumbnail(ctx, pixels, c.Edits); err != nil {
				t.Fatal(err)
			}
		}()
	}
	entries, err := os.ReadDir(temporary)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(reference.Cases) {
		t.Fatal("Go renderer leaked temporary pixel files")
	}
	t.Logf("Matched %d original files through Go renderer bridge", len(reference.Cases))
}
