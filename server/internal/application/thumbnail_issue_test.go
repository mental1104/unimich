package application

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
)

type thumbnailTestStore struct {
	ports.QueueProgressReader
	ports.ManualJobProducer
	sent []domain.ManualJob
}

func (s *thumbnailTestStore) ThumbnailIssues(ctx context.Context, after string, ids []string, ingest bool) ([]domain.ThumbnailIssue, error) {
	if len(ids) != 2 || ids[0] != "still-missing" || ids[1] != "complete" {
		panic("unexpected selection")
	}
	return []domain.ThumbnailIssue{{ID: ids[0]}}, nil
}
func (s *thumbnailTestStore) EnqueueManual(ctx context.Context, j domain.ManualJob) (string, error) {
	s.sent = append(s.sent, j)
	return "ok", nil
}
func TestThumbnailRetryRechecksCoverage(t *testing.T) {
	store := &thumbnailTestStore{}
	jobs := NewManualJobs(store, store, false, nil)
	for _, ids := range [][]string{nil, make([]string, 101)} {
		if _, err := jobs.RetryThumbnails(context.Background(), ids); err == nil {
			t.Fatal("invalid selection")
		}
	}
	n, err := jobs.RetryThumbnails(context.Background(), []string{"still-missing", "complete"})
	if err != nil || n != 1 || len(store.sent) != 1 || store.sent[0].Name != "AssetGenerateThumbnails" || store.sent[0].Queue != "thumbnailGeneration" || store.sent[0].Data.ID != "still-missing" {
		t.Fatalf("unexpected result %v %v %v", err, n, store.sent)
	}
}
