package application

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/mental1104/immich/server/internal/ports"
)

type ingestRecorder struct {
	ports.WorkerMetadataEventStore
	ports.WorkerMetadataEventJobs
	ports.TimelineDateQueue
	marked, queued, dispatched int
}

func (*ingestRecorder) Enabled() bool                                                    { return false }
func (*ingestRecorder) WorkerMetadataAssetUpdated(context.Context, string, string) error { return nil }
func (r *ingestRecorder) MarkEmptyMedia(context.Context, string) error                   { r.marked++; return nil }
func (r *ingestRecorder) QueueWorkerMetadataEventTask(context.Context, string, string) error {
	r.queued++
	return nil
}
func (r *ingestRecorder) QueueWorkerMetadataThumbnail(context.Context, string, json.RawMessage) error {
	r.dispatched++
	return nil
}

func TestIngestSkipsEmptyAndRequeuesRestoredVideo(t *testing.T) {
	r := &ingestRecorder{}
	events := WorkerMetadataEvents{store: r, jobs: r, timeline: &TimelineDates{queue: r}, references: &WorkerMetadataIphoneEvents{}, notifications: r}
	for i, empty := range []bool{true, false} {
		asset := ports.WorkerMetadataAsset{Type: "VIDEO", ID: "sample", NoMediaStreams: empty}
		if err := events.WorkerMetadataExtracted(t.Context(), asset, json.RawMessage(`"sidecar-write"`)); err != nil {
			t.Fatal(err)
		}
		if r.marked != 1 || r.queued != i || r.dispatched != i {
			t.Fatalf("after empty=%v: marked=%d queued=%d dispatched=%d", empty, r.marked, r.queued, r.dispatched)
		}
	}
}

type recheckRecorder struct {
	*ingestRecorder
	ports.TimelineDateStore
	checked []string
}

func (*recheckRecorder) Enabled() bool { return true }
func (r *recheckRecorder) RecheckProtectedDate(_ context.Context, id string) error {
	r.checked = append(r.checked, id)
	return nil
}

func TestIngestRechecksProtectedImageAfterMetadata(t *testing.T) {
	r := &recheckRecorder{ingestRecorder: &ingestRecorder{}}
	dates := &TimelineDates{store: r, queue: r, scanning: true}
	events := WorkerMetadataEvents{store: r, jobs: r, timeline: dates, references: &WorkerMetadataIphoneEvents{}, notifications: r}
	for _, kind := range []string{"IMAGE", "VIDEO"} {
		if err := events.WorkerMetadataExtracted(t.Context(), ports.WorkerMetadataAsset{Type: kind, ID: kind + "-id"}, json.RawMessage(`"sidecar-write"`)); err != nil {
			t.Fatal(err)
		}
	}
	if len(r.checked) != 1 || r.checked[0] != "IMAGE-id" || r.dispatched != 2 {
		t.Fatal(r.checked, r.dispatched)
	}
}
