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
