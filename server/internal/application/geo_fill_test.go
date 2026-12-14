package application

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

func TestGeoFillReservedMetadata(t *testing.T) {
	ctx := context.Background()
	items := []domain.AssetMetadata{{Key: "fork.geo-fill"}}
	s := &AssetMetadata{}
	if _, err := s.Upsert(ctx, domain.Actor{}, items, nil); err == nil {
		t.Fatal("reserved upsert")
	}
	if err := s.Delete(ctx, domain.Actor{}, items, nil); err == nil {
		t.Fatal("reserved deletion")
	}
	if _, _, err := (&Media{}).Upload(ctx, domain.Actor{}, domain.MediaCreate{Metadata: []domain.Metadata{{Key: "fork.geo-fill"}}}); err == nil {
		t.Fatal("reserved upload")
	}
}

type geoSidecar struct {
	sidecarCancellationBoundary
	released []string
	tags     map[string]any
}

func (p *geoSidecar) WorkerSidecarForWrite(ctx context.Context, id string) (*ports.WorkerSidecarWriteAsset, error) {
	asset, err := p.sidecarCancellationBoundary.WorkerSidecarForWrite(ctx, id)
	asset.Exif.LockedProperties = []string{"fork.geo-fill", "description"}
	return asset, err
}
func (p *geoSidecar) UnlockWorkerSidecarProperties(_ context.Context, _ string, locks []string) error {
	p.released = locks
	return nil
}
func (p *geoSidecar) WriteWorkerSidecarTags(_ context.Context, _ string, tags map[string]any) (bool, error) {
	p.tags = tags
	return true, nil
}
func TestGeoFillUnrelatedSidecarEdit(t *testing.T) {
	p := &geoSidecar{}
	out, err := NewWorkerSidecarWrite(p, p).HandleWorkerJob(context.Background(), ports.QueuedJob{Queue: "sidecar", Name: "SidecarWrite", Data: json.RawMessage(`{"id":"1970"}`)})
	if err != nil || out != domain.WorkerJobSuccess || !slices.Equal(p.released, []string{"description"}) {
		t.Fatal(out, err, p.released)
	}
	for _, key := range []string{"GPSLatitude", "GPSLongitude"} {
		if _, ok := p.tags[key]; ok {
			t.Fatal("unexpected GPS sidecar tag")
		}
	}
}
