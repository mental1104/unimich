package main

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/mental1104/immich/server/internal/history"
)

func TestExivFields(t *testing.T) {
	const valid = "Exif.Photo.DateTimeOriginal  Ascii  20  2024:02:29 12:34:56\n"
	const zone = "Exif.Photo.OffsetTimeOriginal Ascii 7 +08:00\n"
	if d, z, ok := exivFields([]byte(zone+valid), true); !ok || d != "2024:02:29 12:34:56" || z != "+08:00" {
		t.Fatal("date and offset")
	}
	for _, v := range []string{"", valid + valid, zone, valid + "warning", "Xmp.exif.DateTimeOriginal Ascii 20 2024:02:29 12:34:56", "Exif.Photo.DateTimeOriginal Ascii 20 2023:02:29 12:34:56", "Exif.Photo.DateTimeOriginal Ascii 19 2024:02:29 12:34:56"} {
		if _, _, ok := exivFields([]byte(v), false); ok {
			t.Fatal("ambiguous or invalid date")
		}
	}
	if _, _, ok := exivFields([]byte(valid), true); ok {
		t.Fatal("missing offset")
	}
}

func TestExivHistory(t *testing.T) {
	h := helper{root: t.TempDir(), binary: os.Getenv("UNIMICH_TEST_TOOL"), exiv: os.Getenv("UNIMICH_TEST_EXIV2")}
	if h.binary == "" || h.exiv == "" {
		t.Skip("requires Exiv2 and ExifTool")
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 32, 32)), nil); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(h.root, "sample.jpg")
	if err := os.WriteFile(p, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const date = "2022:01:02 12:34:56"
	req, err := history.Image(p, []string{date, "+08:00", "urn:immich:timeline-date:v1:fixture"})
	if err != nil {
		t.Fatal(err)
	}
	out := h.process(ctx, history.WriteDate, req)
	if len(out) == 0 || h.exivStage.Load() != 1 {
		t.Fatal("stage")
	}
	if string(h.process(ctx, history.AuditDate, out)) != "\x01"+date || h.exivAudit.Load() != 1 {
		t.Fatal("audit")
	}
	if string(h.process(ctx, history.AuditDate, b.Bytes())) != "\x01" {
		t.Fatal("missing date")
	}
	h.exiv = filepath.Join(h.root, "missing")
	if string(h.process(ctx, history.AuditDate, out)) != "\x01"+date || h.exivFallback.Load() != 2 {
		t.Fatal("fallback")
	}
}
