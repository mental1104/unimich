package application

import (
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
	"time"
)

func TestOriginalDateEvidence(t *testing.T) {
	for _, v := range []string{"", "0000:00:00 00:00:00", "2026:02:29 12:00:00", "2026:01:01", "2026-01-01T00:00:00Z"} {
		if ValidOriginalDate(v) {
			t.Fatal("invalid date accepted")
		}
	}
	if !ValidOriginalDate("2024:02:29 12:00:00") {
		t.Fatal("valid leap day rejected")
	}
}

func TestSwitchUSBTimeline(t *testing.T) {
	asset := ports.WorkerTimelineAsset{OriginalFileName: "2026120615304500-0123456789ABCDEF0123456789ABCDEF.jpg", CreatedAt: time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}
	for _, historical := range []bool{true, false} {
		date, err := workerTimelineChoose(asset, historical, nil, nil)
		if err != nil || date["source"] != "filename" || date["instant"] != "2026-12-06T07:30:45.000Z" {
			t.Fatal(date, err)
		}
	}
}

func TestOriginalDateConflicts(t *testing.T) {
	date := ports.WorkerTimelineDate{"instant": "2026-12-06T07:30:45.000Z", "timeZone": "Asia/Shanghai"}
	for value, want := range map[string]bool{"2026:12:06 15:30:45+08:00": true, "2026:12:06 15:30:45.123+08:00": true, "2026:12:13 15:30:45+08:00": false, "invalid": false} {
		if workerTimelineCompatibleOriginal(map[string]any{"XMP:XMP-exif:DateTimeOriginal": value}, date) != want {
			t.Fatal(value)
		}
	}
}
