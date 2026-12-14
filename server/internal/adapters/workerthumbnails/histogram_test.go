package workerthumbnails

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/mental1104/immich/server/internal/histogram"
	"github.com/mental1104/immich/server/internal/ports"
)

// 只有显式指定隔离环境中的二进制时才执行。输入均在测试目录合成。
func TestWorkerThumbnailHistogramBridge(t *testing.T) {
	binary := os.Getenv("UNIMICH_HISTOGRAM_TEST_BINARY")
	if binary == "" {
		t.Skip("isolated native executable required")
	}
	root := t.TempDir()
	renderer, err := NewRenderer(binary, binary, root)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 6, 4))
	for x, c := range []color.NRGBA{
		{R: 255, A: 255}, {G: 255, A: 255}, {B: 255, A: 255},
		{A: 255}, {R: 255, G: 255, B: 255, A: 255}, {B: 255},
	} {
		for y := 0; y < 4; y++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, img); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "fixture.png")
	if err := os.WriteFile(path, pngData.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	want := histogram.Result{
		PixelSource: histogram.Preview, ColorSpace: "srgb", AlgorithmVersion: histogram.CurrentVersion,
		Width: 6, Height: 4, PixelCount: 20,
	}
	want.RedBins[0], want.RedBins[255] = 12, 8
	want.BlueBins, want.GreenBins = want.RedBins, want.RedBins
	for _, bin := range []int{0, 18, 54, 182, 255} {
		want.LumaBins[bin] = 4
	}
	preview, err := renderer.PreviewHistogram(t.Context(), path)
	if err != nil || preview == nil || *preview != want {
		t.Fatalf("incorrect preview histogram: %v", err)
	}
	orientation := "6"
	options := ports.WorkerThumbnailDecodeOptions{Size: 2, Colorspace: "srgb", Orientation: &orientation}
	baseline, err := renderer.DecodeWorkerThumbnail(t.Context(), path, options)
	if err != nil {
		t.Fatal(err)
	}
	defer baseline.Release()
	if baseline.Histogram != nil {
		t.Fatal("disabled statistics returned data")
	}
	options.HistogramSource = histogram.Embedded
	measured, err := renderer.DecodeWorkerThumbnail(t.Context(), path, options)
	if err != nil {
		t.Fatal(err)
	}
	defer measured.Release()
	want.PixelSource, want.Width, want.Height = histogram.Embedded, 4, 6
	if measured.Histogram == nil || *measured.Histogram != want || measured.Width != 2 || measured.Height != 3 {
		t.Fatalf("embedded histogram must use oriented pixels before resize; preview %dx%d", measured.Width, measured.Height)
	}
	before, err := os.ReadFile(baseline.Path)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(measured.Path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("statistics changed preview pixels")
	}
	options.Colorspace, options.HistogramSource = "p3", histogram.Original
	p3, err := renderer.DecodeWorkerThumbnail(t.Context(), path, options)
	if err != nil {
		t.Fatal(err)
	}
	defer p3.Release()
	if p3.Histogram == nil || p3.Histogram.ColorSpace != "p3" || p3.Histogram.PixelSource != histogram.Original || p3.Histogram.PixelCount != 20 {
		t.Fatal("original source or color space lost")
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, pngData.Bytes()) {
		t.Fatal("source changed")
	}
}

func TestInvalidThumbnailHistogramDoesNotBreakDecode(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "fixture")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho '{\"width\":2,\"height\":3,\"channels\":3,\"histogram\":{\"redBins\":[-1]}}'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	renderer, err := NewRenderer(path, path, root)
	if err != nil {
		t.Fatal(err)
	}
	out, err := renderer.DecodeWorkerThumbnail(t.Context(), path, ports.WorkerThumbnailDecodeOptions{
		Colorspace: "srgb", HistogramSource: histogram.Original,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer out.Release()
	if out.Histogram != nil || out.Width != 2 || out.Height != 3 || out.Channels != 3 {
		t.Fatal("invalid supplemental data must not suppress decode result")
	}
}
