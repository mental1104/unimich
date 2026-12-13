package application

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
	"time"
)

type noticeStore struct {
	ports.WorkerTimelineStore
	saved   []string
	initial bool
}

func (s *noticeStore) WorkerTimelineAsset(context.Context, string) (*ports.WorkerTimelineAsset, error) {
	a := &ports.WorkerTimelineAsset{Type: "IMAGE", Initial: s.initial}
	if !s.initial {
		d := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		zone := "UTC"
		a.DateTimeOriginal = &d
		a.TimeZone = &zone
	}
	return a, nil
}
func (s *noticeStore) WorkerTimelineSaved(context.Context, string) (ports.WorkerTimelineSaved, error) {
	if s.initial {
		return ports.WorkerTimelineSaved{}, nil
	}
	return ports.WorkerTimelineSaved{Manual: []byte("{}")}, nil
}
func (s *noticeStore) SaveTimelineNotice(_ context.Context, _ string, v []string) error {
	s.saved = v
	return nil
}

type noticeFiles struct {
	ports.WorkerTimelineFiles
	tags  map[string]any
	quick string
}

func (f noticeFiles) ReadWorkerTimelineTags(context.Context, string, bool) (map[string]any, error) {
	return f.tags, nil
}
func (f noticeFiles) QuickOriginalDate(context.Context, string) string { return f.quick }
func TestTimelineNoRewrite(t *testing.T) {
	const stamp = "2025:01:01 00:00:00"
	for _, tc := range []struct {
		name, date, quick    string
		warning, known, fail bool
		n                    int
	}{
		{"incremental", "", stamp, false, false, false, 0},
		{"both", stamp, "", false, false, false, 0},
		{"different", "2024:01:01 00:00:00", "", false, false, false, 1},
		{"notice", stamp, "", true, true, false, 1},
		{"unknown", stamp, "", true, false, true, 0},
		{"absent", "", "", true, true, true, 0},
		{"invalid", "2025:02:30 00:00:00", "", true, true, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &noticeStore{initial: tc.quick != ""}
			tags := map[string]any{"EXIF:ExifIFD:DateTimeOriginal": tc.date}
			if tc.warning {
				tags["warnings"] = []any{"warning"}
			}
			if tc.known {
				tags["dateNotices"] = []string{"Invalid EXIF text encoding for UserComment"}
			}
			h := NewWorkerTimelineDate(store, noticeFiles{tags: tags, quick: tc.quick}, nil, "")
			got, err := h.FreezeWorkerTimelineDate(context.Background(), "test")
			if tc.fail {
				if err == nil || err.Error() != "TIMELINE_METADATA_WARNING" {
					t.Fatal(got, err)
				}
				return
			}
			if err != nil || got != domain.TimelineExifPresent || len(store.saved) != tc.n {
				t.Fatal(got, err, store.saved)
			}
		})
	}
}
