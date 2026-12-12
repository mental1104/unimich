package application

import (
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/ports"
)

func TestMobileMetadataWallClock(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	wall := time.Date(2025, 1, 1, 1, 2, 3, 0, time.UTC)
	captured := wall.Add(-8 * time.Hour)
	const root = "/photos/phone"
	for _, tc := range []struct {
		name                        string
		external, explicit, sidecar bool
		path                        string
		created, modified           time.Time
		fix                         bool
	}{
		{"upload", false, false, false, "IMG_1234.PNG", captured, wall, true},
		{"upload-repeat", false, false, false, "IMG_1234.PNG", captured, captured, true},
		{"explicit-utc", false, true, false, "IMG_1234.PNG", captured, wall, false},
		{"edited-sidecar", false, false, true, "IMG_1234.PNG", captured, wall, false},
		{"already-utc", false, false, false, "IMG_1234.PNG", wall, captured, false},
		{"game", false, false, false, "123_20250101010203_1.png", captured, captured, false},
		{"backup", true, false, false, root + "/IMG_20250101_010203.PNG", wall, captured.Add(2 * time.Second), true},
		{"wrong-folder", true, false, false, root + "2/IMG_20250101_010203.PNG", wall, captured, false},
		{"wrong-date", true, false, false, root + "/IMG_20250101_010204.PNG", wall, captured, false},
		{"no-proof", true, false, false, root + "/IMG_20250101_010203.PNG", wall, captured.Add(time.Hour), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := ports.WorkerMetadataAsset{Type: "IMAGE", OriginalFileName: tc.path, OriginalPath: tc.path, IsExternal: tc.external, FileCreatedAt: tc.created}
			if tc.sidecar {
				a.Files = []ports.WorkerMetadataReadFile{{Type: "sidecar"}}
			}
			tags := ports.WorkerMetadataParsedTags{Dates: map[string]ports.WorkerMetadataDate{"DateTimeOriginal": {Value: wall, HasZone: tc.explicit}}}
			got := workerMetadataChooseDates(a, tags, ports.WorkerMetadataFileStat{ModifiedAt: tc.modified}, wall, loc, root)
			if !got.LocalDateTime.Equal(wall) {
				t.Fatal("wall changed")
			}
			if tc.fix {
				if !got.DateTimeOriginal.Equal(captured) || got.TimeZone == nil || *got.TimeZone != "UTC+8" {
					t.Fatal(got)
				}
			} else if !got.DateTimeOriginal.Equal(wall) || got.TimeZone != nil {
				t.Fatal(got)
			}
		})
	}
}

func TestReextractVerifiedMobileDate(t *testing.T) {
	wall := time.Date(2024, 12, 31, 23, 59, 59, 321000000, time.UTC)
	a := ports.WorkerMetadataAsset{Type: "IMAGE", IsExternal: true, LocalDateTime: wall, FileCreatedAt: wall.Add(-8 * time.Hour), OriginalPath: "/archive/old.jpg"}
	loc := time.FixedZone("UTC+8", 8*3600)
	got, ok := mobileCaptureDate(a, wall, time.Time{}, loc, "/phone")
	if !ok || !got.DateTimeOriginal.Equal(a.FileCreatedAt) || !got.LocalDateTime.Equal(wall) {
		t.Fatal(got)
	}
	if _, ok := mobileCaptureDate(a, wall.Add(time.Minute), time.Time{}, loc, "/phone"); ok {
		t.Fatal("stale wall time reused")
	}
}
