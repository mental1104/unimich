package application

import (
	"context"
	"errors"
	"testing"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/histogram"
	"github.com/mental1104/immich/server/internal/ports"
)

// 只模拟普通照片任务实际使用的接口。原片解码调用数、输入来源和提交顺序均可验证。
type histogramFixture struct {
	ports.WorkerThumbnailAssetStore
	ports.WorkerThumbnailRenderer
	ports.WorkerMediaPaths
	decodeCount     int
	requestedSource string
	missing, saved  bool
	saveError       error
}

func (*histogramFixture) WorkerThumbnailImagePolicy(context.Context) (ports.WorkerThumbnailImagePolicy, error) {
	return ports.WorkerThumbnailImagePolicy{Preview: ports.WorkerThumbnailEncoding{Size: 1440}}, nil
}

func (*histogramFixture) WorkerImagePath(_, _, kind, _ string, _ bool) string { return kind }
func (*histogramFixture) EnsureWorkerFolders(context.Context, string) error   { return nil }
func (*histogramFixture) ExtractWorkerThumbnail(context.Context, string) (*ports.WorkerThumbnailExtract, error) {
	return &ports.WorkerThumbnailExtract{Path: "embedded.jxl", Format: "jxl", Release: func() error { return nil }}, nil
}
func (f *histogramFixture) DecodeWorkerThumbnail(_ context.Context, path string, opts ports.WorkerThumbnailDecodeOptions) (ports.WorkerThumbnailPixels, error) {
	f.decodeCount++
	f.requestedSource = opts.HistogramSource
	if opts.HistogramSource == histogram.Embedded && path != "embedded.jxl" {
		return ports.WorkerThumbnailPixels{}, errors.New("wrong embedded source")
	}
	pixels := ports.WorkerThumbnailPixels{Width: 2, Height: 2}
	if !f.missing && opts.HistogramSource != "" {
		pixels.Histogram = &histogram.Result{PixelSource: opts.HistogramSource, Width: 2, Height: 2}
	}
	return pixels, nil
}

func (*histogramFixture) RenderWorkerThumbnail(context.Context, ports.WorkerThumbnailPixels, ports.WorkerThumbnailRenderOptions, string) (ports.WorkerThumbnailImageInfo, error) {
	return ports.WorkerThumbnailImageInfo{}, nil
}
func (*histogramFixture) HashWorkerThumbnail(context.Context, ports.WorkerThumbnailPixels, []domain.FaceEdit) ([]byte, error) {
	return []byte{3}, nil
}
func (*histogramFixture) UpsertWorkerThumbnailFiles(context.Context, []ports.WorkerThumbnailFile) error {
	return nil
}
func (f *histogramFixture) SaveWorkerThumbnailHash(context.Context, string, []byte) error {
	f.saved = f.saveError == nil
	return f.saveError
}

func TestWorkerThumbnailHistogram(t *testing.T) {
	for _, tt := range []struct {
		name, path, revision, source string
		missing, fail, disabled      bool
	}{
		{name: "original", path: "source.jpg", revision: "a", source: histogram.Original},
		{name: "embedded", path: "source.NEF", revision: "b", source: histogram.Embedded},
		{name: "sony embedded", path: "source.ArW", revision: "b", source: histogram.Embedded},
		{name: "old decoder", path: "source.jpg", revision: "c", source: histogram.Original, missing: true},
		{name: "failed image", path: "source.jpg", revision: "d", source: histogram.Original, fail: true},
		{name: "no revision", path: "source.jpg"},
		{name: "not configured", path: "source.jpg", revision: "e", disabled: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &histogramFixture{missing: tt.missing}
			if tt.fail {
				f.saveError = errors.New("save failed")
			}
			handler := NewWorkerAssetThumbnails(f, f, nil, f, nil, f, f, nil, nil, false)
			asset := ports.WorkerThumbnailAssetData{Type: "IMAGE", ID: "photo", OriginalPath: tt.path, OriginalFileName: tt.path, CaptureRevision: tt.revision}
			delivered := 0
			if !tt.disabled {
				handler.OnHistogram = func(_ context.Context, a ports.WorkerThumbnailAssetData, h *histogram.Result) {
					delivered++
					if !f.saved || a.ID != asset.ID || a.CaptureRevision != tt.revision || h == nil || h.PixelSource != tt.source {
						t.Fatal("unexpected histogram source, version or delivery order")
					}
				}
			}
			cfg, _ := f.WorkerThumbnailImagePolicy(t.Context())
			outcome, err := handler.generate(t.Context(), asset, cfg)
			if err != f.saveError || (!tt.fail && outcome != domain.WorkerJobSuccess) {
				t.Fatalf("unexpected result %v: %v", outcome, err)
			}
			want := 0
			if tt.source != "" && !tt.missing && !tt.fail {
				want = 1
			}
			if delivered != want || f.decodeCount != 1 || f.requestedSource != tt.source {
				t.Fatalf("decodes %d, source %q, deliveries %d", f.decodeCount, f.requestedSource, delivered)
			}
		})
	}
}

type sonyJPEGFixture struct {
	histogramFixture
	released bool
}

func (f *sonyJPEGFixture) ExtractWorkerThumbnail(context.Context, string) (*ports.WorkerThumbnailExtract, error) {
	return &ports.WorkerThumbnailExtract{Path: "camera.jpg", Format: "jpeg", Release: func() error {
		f.released = true
		return nil
	}}, nil
}

func (f *sonyJPEGFixture) DecodeWorkerThumbnail(_ context.Context, path string, opts ports.WorkerThumbnailDecodeOptions) (ports.WorkerThumbnailPixels, error) {
	if path != "camera.jpg" || opts.HistogramSource != histogram.Embedded || opts.Orientation == nil || *opts.Orientation != "6" {
		return ports.WorkerThumbnailPixels{}, errors.New("expected the oriented camera JPEG")
	}
	return ports.WorkerThumbnailPixels{Width: 4000, Height: 6000}, nil
}

func TestSonyARWCameraJPEG(t *testing.T) {
	f := &sonyJPEGFixture{}
	handler := NewWorkerAssetThumbnails(f, f, nil, f, nil, f, f, nil, nil, false)
	handler.OnHistogram = func(context.Context, ports.WorkerThumbnailAssetData, *histogram.Result) {}
	asset := ports.WorkerThumbnailAssetData{
		Type: "IMAGE", OriginalFileName: "sample.ARW", OriginalPath: "sample.ARW", CaptureRevision: "a",
		Exif: ports.WorkerThumbnailExif{Orientation: new("6")},
	}
	cfg, _ := f.WorkerThumbnailImagePolicy(t.Context())
	d, err := handler.extract(t.Context(), asset, cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	if !d.fullsize || d.convert || f.released {
		t.Fatal("the camera JPEG should be available for the full-size copy without conversion")
	}
	if err := d.close(); err != nil || !f.released {
		t.Fatal("embedded file was not released")
	}
}
