package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"os/exec"
	"testing"

	"github.com/mental1104/immich/server/internal/domain"
)

func TestGeoFillProtectsExistingCoordinates(t *testing.T) {
	for _, key := range []string{"GPS:GPSLatitude", "XMP-exif:Copy1:GPSLongitude", "QuickTime:GPSCoordinates", "GPS:GPSLongitudeRef"} {
		if !(geoFillTags{key: 0}).hasGeoTag() {
			t.Errorf("Existing %s was ignored", key)
		}
	}
	if (geoFillTags{"File:FileType": "JPEG", "ExifIFD:DateTimeOriginal": "2000:01:01 12:00:00"}).hasGeoTag() {
		t.Error("Unrelated EXIF mistaken for GPS")
	}
}

func TestGeoFillEmbedFile(t *testing.T) {
	tool := os.Getenv("UNIMICH_TEST_TOOL")
	if tool == "" {
		t.Skip("Requires the packaged ExifTool")
	}
	ctx := context.Background()
	files, err := NewMediaFiles(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	owner := domain.NewFutoUUID()
	im := image.NewRGBA(image.Rect(0, 0, 32, 32))
	var jpg, pngData bytes.Buffer
	if err = jpeg.Encode(&jpg, im, nil); err != nil {
		t.Fatal(err)
	}
	if err = png.Encode(&pngData, im); err != nil {
		t.Fatal(err)
	}
	samples := map[string][]byte{".jpg": jpg.Bytes(), ".png": pngData.Bytes()}
	if fixture := os.Getenv("UNIMICH_GEO_FILL_TEST_HEIC"); fixture != "" {
		samples[".heic"], err = os.ReadFile(fixture)
		if err != nil {
			t.Fatal(err)
		}
	}
	for ext, data := range samples {
		t.Run(ext, func(t *testing.T) {
			cmd := exec.Command("/usr/bin/perl", tool, "-config", "", "-EXIF:DateTimeOriginal=2015:06:07 12:13:14", "-EXIF:ISO=400", "-EXIF:FNumber=5.6", "-o", "-", "-")
			cmd.Stdin = bytes.NewReader(data)
			raw, e := cmd.Output()
			if e != nil {
				t.Fatal(e)
			}
			original, e := files.Stage(ctx, owner, "sample"+ext, ext, "IMAGE", bytes.NewReader(raw))
			if e != nil {
				t.Fatal(e)
			}
			defer files.Discard(ctx, original)
			for _, point := range [][2]float64{{-35.125003, -124.0863001}, {0, 12.562}, {40.533, 113.704}} {
				next, e := files.stageGeoFill(ctx, tool, owner, original, point[0], point[1])
				if e != nil {
					t.Fatal(e)
				}
				defer files.Discard(ctx, next)
				value, e := os.ReadFile(original.Path)
				if e != nil || !bytes.Equal(raw, value) || original.Path == next.Path {
					t.Fatal("Source was modified")
				}
				// 用另一套读参核对 EXIF 的有符号位置，并从同一图像本体恢复两份完整文件。
				meta, e := exec.Command("/usr/bin/perl", tool, "-config", "", "-n", "-j", "-GPSLatitude", "-GPSLongitude", "-DateTimeOriginal", "-ISO", "-FNumber", next.Path).Output()
				var rows []struct {
					GPSLatitude, GPSLongitude, ISO, FNumber float64
					DateTimeOriginal                        string
				}
				if e != nil || json.Unmarshal(meta, &rows) != nil || len(rows) != 1 {
					t.Fatal("Missing metadata", e)
				}
				row := rows[0]
				if math.Abs(row.GPSLatitude-point[0]) > 1e-7 || math.Abs(row.GPSLongitude-point[1]) > 1e-7 || row.ISO != 400 || row.FNumber != 5.6 || row.DateTimeOriginal != "2015:06:07 12:13:14" {
					t.Fatal("Incorrect GPS or changed camera metadata")
				}
				nextBytes, e := os.ReadFile(next.Path)
				if e != nil {
					t.Fatal(e)
				}
				restored, e := domain.VerifyContentVersion(raw, *next.Evidence)
				if e != nil || !bytes.Equal(restored, nextBytes) {
					t.Fatal("GPS version was not recoverable", e)
				}
				restored, e = domain.VerifyContentVersion(nextBytes, *original.Evidence)
				if e != nil || !bytes.Equal(restored, raw) {
					t.Fatal("Original was not recoverable", e)
				}
				_, e = files.stageGeoFill(ctx, tool, owner, next, 10, 20)
				var fault *domain.Fault
				if !errors.As(e, &fault) || fault.Kind != domain.Conflict {
					t.Fatal("Pre-existing GPS accepted", e)
				}
			}
		})
	}
}
