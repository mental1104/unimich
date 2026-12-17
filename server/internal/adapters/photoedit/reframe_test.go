package photoedit

import (
	"bytes"
	"image"
	"image/jpeg"
	"os"
	"testing"
)

func TestRenderCrop(t *testing.T) {
	if _, err := os.Stat("/usr/local/bin/unimich-reframe"); os.IsNotExist(err) {
		t.Skip("requires packaged renderer")
	}
	f, err := os.CreateTemp(t.TempDir(), "input*.jpg")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = jpeg.Encode(f, image.NewGray(image.Rect(0, 0, 60, 40)), nil); err != nil {
		t.Fatal(err)
	}
	data, err := (&Files{}).RenderCrop(t.Context(), f, []string{"1", "2", "16", "10", "90"})
	if err != nil {
		t.Fatal(err)
	}
	if err = (&Files{Root: t.TempDir()}).SaveUpload(t.Context(), "00000000-0000-4000-8000-000000000001", "00000000-0000-8000-8000-000000000002", "jpg", data); err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds() != image.Rect(0, 0, 10, 16) {
		t.Fatal(err)
	}
	if _, err = (&Files{}).RenderCrop(t.Context(), f, []string{"55", "2", "16", "10"}); err == nil {
		t.Fatal("overflow")
	}
}

// 对齐时保留 JPEG 原始量化精度，未对齐时不能挪动用户选定的起点。
func TestRenderCropJPEGPrecision(t *testing.T) {
	if _, err := os.Stat("/usr/local/bin/unimich-reframe"); os.IsNotExist(err) {
		t.Skip("requires packaged renderer")
	}
	f, err := os.CreateTemp(t.TempDir(), "pattern*.jpg")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	pattern := image.NewGray(image.Rect(0, 0, 96, 80))
	for i := range pattern.Pix {
		pattern.Pix[i] = byte(i*71 + i/96*31)
	}
	if err = jpeg.Encode(f, pattern, &jpeg.Options{Quality: 83}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	original, err := jpeg.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		left         string
		x, tolerance int
	}{{"16", 16, 0}, {"17", 17, 8}} {
		data, err := (&Files{}).RenderCrop(t.Context(), f, []string{tc.left, "8", "45", "37"})
		if err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil || img.Bounds() != image.Rect(0, 0, 45, 37) {
			t.Fatalf("invalid crop: %v", err)
		}
		sum := 0
		for y := 0; y < 37; y++ {
			for x := 0; x < 45; x++ {
				r, _, _, _ := original.At(tc.x+x, 8+y).RGBA()
				actual, _, _, _ := img.At(x, y).RGBA()
				sum += max(int(actual>>8)-int(r>>8), int(r>>8)-int(actual>>8))
				if delta := int(actual>>8) - int(r>>8); delta > tc.tolerance || delta < -tc.tolerance {
					t.Fatalf("left %s pixel (%d,%d) delta %d", tc.left, x, y, delta)
				}
			}
		}
		if sum > 45*37 {
			t.Fatalf("mean error exceeds one level: %d", sum)
		}
	}
}
