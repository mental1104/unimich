package application

import (
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
	"time"
)

func TestTimelineSharedExisting(t *testing.T) {
	date := ports.WorkerTimelineDate{"instant": "2020-01-01T00:00:00Z", "timeZone": "UTC"}
	tags := map[string]any{"EXIF:IFD0:DateTimeOriginal": "2020:01:01 00:00:00", "File:FileType": "JPEG"}
	if !workerTimelineSharedExisting(tags, date) {
		t.Fatal("matching IFD0")
	}
	for k, v := range map[string]any{"File:FileType": "PNG", "EXIF:IFD0:DateTimeOriginal": "invalid", "XMP:XMP-exif:DateTimeOriginal": "2020:01:01 00:00:01", "warnings": []any{"unknown"}} {
		old := tags[k]
		tags[k] = v
		if workerTimelineSharedExisting(tags, date) {
			t.Fatal(k)
		}
		if old == nil {
			delete(tags, k)
		} else {
			tags[k] = old
		}
	}
}

func TestTimelineMobileInstant(t *testing.T) {
	stamp := time.Date(2024, 3, 31, 19, 15, 0, 0, time.UTC)
	zone := "+08:00"
	a := ports.WorkerTimelineAsset{LocalDateTime: stamp, DateTimeOriginal: &stamp, TimeZone: &zone, MobileCreated: &stamp}
	d, err := workerTimelineChoose(a, true, nil, nil)
	if err != nil || d["instant"] != "2024-03-31T19:15:00.000Z" {
		t.Fatal(d, err)
	}
	a.LocalDateTime = stamp.Add(8 * time.Hour)
	tags := map[string]any{"EXIF:ExifIFD:DateTimeOriginal": "2024:04:01 03:15:00"}
	if !timelineNoticeMatches(a, tags) {
		t.Fatal("date evidence")
	}
	a.MobileCreated = nil
	if timelineNoticeMatches(a, tags) {
		t.Fatal("missing evidence")
	}
	d, err = workerTimelineChoose(a, true, nil, nil)
	if err != nil || d["instant"] != "2024-03-31T19:15:00.000Z" {
		t.Fatal(d, err)
	}
}

func TestTimelineDatabaseFallback(t *testing.T) {
	for _, kind := range []string{"BMP", "GIF", "HEIC", "DNG", "APNG", "WEBP", "JPEG", "PNG", ""} {
		tags := map[string]any{"File:FileType": kind, "warnings": []any{"non-date field"}}
		want := kind != "" && kind != "JPEG" && kind != "PNG"
		for _, phase := range []string{"", "locked", "prepared", "embedded"} {
			if timelineDatabaseFallback(tags, phase) != (want && (phase == "" || phase == "locked")) {
				t.Fatal(kind, phase)
			}
		}
		delete(tags, "warnings")
		tags["EXIF:ExifIFD:DateTimeOriginal"] = "2020:01:01 00:00:00"
		if timelineDatabaseFallback(tags, "") {
			t.Fatal("existing date", kind)
		}
	}
}

func TestTimelineStandaloneIFD(t *testing.T) {
	stamp := time.Date(2026, 1, 1, 22, 0, 0, 0, time.UTC)
	a := ports.WorkerTimelineAsset{FileCreatedAt: stamp, DateTimeOriginal: &stamp, LocalDateTime: stamp.Add(8 * time.Hour)}
	tags := map[string]any{"EXIF:IFD0:DateTimeOriginal": "2026:01:02 06:00:00"}
	date := ports.WorkerTimelineDate{"instant": "2026-01-01T22:00:00Z"}
	if !timelineStandaloneIFD(a, tags, date) {
		t.Fatal("matching date")
	}
	changed := stamp.Add(time.Minute)
	a.MobileCreated = &changed
	if timelineStandaloneIFD(a, tags, date) {
		t.Fatal("phone conflict")
	}
	a.MobileCreated = nil
	a.LocalDateTime = stamp
	if timelineStandaloneIFD(a, tags, date) {
		t.Fatal("local date conflict")
	}
	a.LocalDateTime = stamp.Add(8 * time.Hour)
	a.FileCreatedAt = changed
	if timelineStandaloneIFD(a, tags, date) {
		t.Fatal("file date changed")
	}
}
