package photoedit

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// renderReference 只包含原版渲染函数实际生成的合成结果，SVG和成片摘要均来自冻结原服务。
type renderReference struct {
	Kind  string `json:"kind"`
	Cases []struct {
		ID     string                 `json:"id"`
		Input  string                 `json:"input"`
		Render domain.PhotoEditRender `json:"render"`
		Image  struct {
			SHA256 string `json:"sha256"`
		} `json:"image"`
		Annotation struct {
			SHA256        string `json:"sha256"`
			Width, Height int
		} `json:"annotation"`
		SVGHash string `json:"svgSHA256"`
	} `json:"cases"`
}

// renderGoldens 为t读取显式合成参照；未配置表示普通包检查不运行镜像工件，专项执行器必须拒绝skip。
func renderGoldens(t *testing.T) (string, renderReference) {
	t.Helper()
	directory := os.Getenv("UNIMICH_PHOTO_EDIT_RENDER_GOLDENS")
	if directory == "" {
		t.Skip("explicit synthetic render reference required")
	}
	if !filepath.IsAbs(directory) {
		t.Fatal("absolute synthetic render reference required")
	}
	raw, e := os.ReadFile(filepath.Join(directory, "manifest.json"))
	if e != nil {
		t.Fatal(e)
	}
	var reference renderReference
	if json.Unmarshal(raw, &reference) != nil || reference.Kind != "original_photo_edit_render_artifacts" || len(reference.Cases) != 84 {
		t.Fatal("incomplete original render reference")
	}
	return directory, reference
}

// TestOriginalAnnotationSVG 对照原函数实际传给Sharp.composite的全部SVG字节，包含布局碰撞及toFixed边界。
func TestOriginalAnnotationSVG(t *testing.T) {
	directory, reference := renderGoldens(t)
	for _, sample := range reference.Cases {
		t.Run(sample.ID, func(t *testing.T) {
			expected, e := os.ReadFile(filepath.Join(directory, "reference", sample.ID+".svg"))
			if e != nil || digest(expected) != sample.SVGHash {
				t.Fatal("source annotation SVG drift")
			}
			actual, e := annotationSVG(sample.Annotation.Width, sample.Annotation.Height, sample.Render)
			if e != nil {
				t.Fatal(e)
			}
			if string(actual) != string(expected) {
				t.Fatalf("annotation SVG differs: got=%s want=%s", actual, expected)
			}
		})
	}
}

// TestPhotoEditRenderNative 经实际Go FD接线核验成片/标注编码字节，并独立回读原片保证未被修改。
func TestPhotoEditRenderNative(t *testing.T) {
	directory, reference := renderGoldens(t)
	root := t.TempDir()
	files := &Files{Root: root}
	const owner = "ec61cc01-3ca1-42ad-858a-82994a2cf7bd"
	for index, sample := range reference.Cases {
		t.Run(sample.ID, func(t *testing.T) {
			id := fmt.Sprintf("00000000-0000-4000-8000-%012d", index+1)
			folder := filepath.Join(root, owner, id)
			if e := os.MkdirAll(folder, 0700); e != nil {
				t.Fatal(e)
			}
			original, e := os.ReadFile(filepath.Join(directory, "inputs", sample.Input))
			if e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(filepath.Join(folder, "original-input.jpg"), original, 0600); e != nil {
				t.Fatal(e)
			}
			if e = files.SaveRender(context.Background(), owner, id, sample.Render); e != nil {
				t.Fatal(e)
			}
			for _, output := range []struct{ name, hash string }{{"image.jpg", sample.Image.SHA256}, {"annotation.png", sample.Annotation.SHA256}} {
				raw, e := os.ReadFile(filepath.Join(folder, output.name))
				if e != nil || digest(raw) != output.hash {
					t.Fatalf("native output differs: %s %v", output.name, e)
				}
			}
			preserved, e := os.ReadFile(filepath.Join(folder, "original-input.jpg"))
			if e != nil || digest(preserved) != digest(original) {
				t.Fatal("render modified original input")
			}
		})
	}
}
