package application

import (
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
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
