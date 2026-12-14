package application

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

func TestWorkerMetadataLockedDates(t *testing.T) {
	original := time.Date(2000, 2, 1, 0, 0, 0, 0, time.UTC)
	asset := ports.WorkerMetadataAsset{FileCreatedAt: original, LocalDateTime: original.Add(time.Hour)}
	edited := time.Date(2021, 4, 12, 18, 23, 56, 151234000, time.UTC)
	for _, zone := range []string{"+08:00", "UTC+8", "Asia/Shanghai"} {
		dates, keep := workerMetadataLockedDates(asset, ports.WorkerMetadataSavedDate{DateTimeOriginal: &edited, TimeZone: &zone})
		if keep || !dates.DateTimeOriginal.Equal(edited) || !dates.LocalDateTime.Equal(edited.Add(8*time.Hour)) {
			t.Fatalf("manual date %s: %+v (keep=%v)", zone, dates, keep)
		}
	}
	invalid := "not/a-zone"
	for _, saved := range []ports.WorkerMetadataSavedDate{
		{GeoFill: true, DateTimeOriginal: &edited}, {DateTimeOriginal: &edited, TimeZone: &invalid}, {},
	} {
		dates, keep := workerMetadataLockedDates(asset, saved)
		if !keep || !dates.DateTimeOriginal.Equal(original) || !dates.LocalDateTime.Equal(asset.LocalDateTime) {
			t.Fatalf("failed to preserve capture: %+v (keep=%v)", dates, keep)
		}
	}
}

type sidecarDateProbe struct {
	sidecarCancellationBoundary
	versions []string
	zone     string
	released []string
	writes   []map[string]any
}

func (p *sidecarDateProbe) WorkerSidecarForWrite(context.Context, string) (*ports.WorkerSidecarWriteAsset, error) {
	date := p.versions[0]
	if len(p.versions) > 1 {
		p.versions = p.versions[1:]
	}
	return &ports.WorkerSidecarWriteAsset{
		WorkerSidecarAsset: ports.WorkerSidecarAsset{ID: "1", OriginalPath: "clip.mov"},
		Exif: ports.WorkerSidecarExif{DateTimeOriginal: &date, TimeZone: &p.zone, Description: "title",
			LockedProperties: []string{"dateTimeOriginal", "timeZone", "description", "fork.geo-fill"}},
	}, nil
}

func (p *sidecarDateProbe) WriteWorkerSidecarTags(_ context.Context, _ string, tags map[string]any) (bool, error) {
	p.writes = append(p.writes, tags)
	return true, nil
}

func (p *sidecarDateProbe) UnlockWorkerSidecarProperties(_ context.Context, _ string, properties []string) error {
	p.released = properties
	return nil
}

func TestWorkerSidecarDateLocks(t *testing.T) {
	job := ports.QueuedJob{Queue: "sidecar", Name: "SidecarWrite", Data: json.RawMessage(`{"id":"1"}`)}
	const first, second, third = "2021-02-03T11:02:03.123Z", "2021-02-03T12:03:04.567Z", "2021-02-03T13:34:45.678Z"
	t.Run("newer edit during write", func(t *testing.T) {
		p := &sidecarDateProbe{versions: []string{first, second}, zone: "+08:00"}
		out, err := NewWorkerSidecarWrite(p, p).HandleWorkerJob(t.Context(), job)
		if err != nil || out != domain.WorkerJobSuccess || !slices.Equal(p.released, []string{"description"}) {
			t.Fatal(out, err, p.released)
		}
		if len(p.writes) != 2 || p.writes[0]["DateTimeOriginal"] != "2021-02-03T19:02:03.123+08:00" ||
			len(p.writes[1]) != 1 || p.writes[1]["DateTimeOriginal"] != "2021-02-03T20:03:04.567+08:00" {
			t.Fatalf("unexpected sidecar writes: %v", p.writes)
		}
	})
	t.Run("bounded retry", func(t *testing.T) {
		p := &sidecarDateProbe{versions: []string{first, second, third}, zone: "Asia/Shanghai"}
		_, err := NewWorkerSidecarWrite(p, p).HandleWorkerJob(t.Context(), job)
		if err == nil || len(p.writes) != 2 || p.released != nil {
			t.Fatal(err, p.writes, p.released)
		}
	})
	t.Run("invalid zone keeps XMP", func(t *testing.T) {
		p := &sidecarDateProbe{versions: []string{first}, zone: "invalid"}
		out, err := NewWorkerSidecarWrite(p, p).HandleWorkerJob(t.Context(), job)
		if err != nil || out != domain.WorkerJobSuccess || len(p.writes) != 1 || !slices.Equal(p.released, []string{"description"}) {
			t.Fatal(out, err, p.writes, p.released)
		}
		if _, exists := p.writes[0]["DateTimeOriginal"]; exists {
			t.Fatal("invalid offset must not clear sidecar date")
		}
	})
}
