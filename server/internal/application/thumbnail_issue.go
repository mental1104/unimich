package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
)

type thumbnailIssueReader interface {
	ThumbnailIssues(context.Context, string, []string, bool) ([]domain.ThumbnailIssue, error)
}

func (s *ManualJobs) ThumbnailIssues(ctx context.Context, after string, ids []string, ingest bool) ([]domain.ThumbnailIssue, error) {
	if after == "" {
		after = "00000000-0000-0000-0000-000000000000"
	}
	reader, ok := s.progress.(thumbnailIssueReader)
	if !ok {
		return nil, errors.New("thumbnail issue reader unavailable")
	}
	return reader.ThumbnailIssues(ctx, after, ids, ingest)
}

func (s *ManualJobs) RetryThumbnails(ctx context.Context, ids []string) (int, error) {
	if len(ids) == 0 || len(ids) > 100 {
		return 0, &domain.Fault{Kind: domain.Invalid, Message: "Expected 1 to 100 thumbnail IDs"}
	}
	rows, err := s.ThumbnailIssues(ctx, "", ids, false)
	if err != nil {
		return 0, err
	}
	for i, row := range rows {
		_, err = s.producer.EnqueueManual(ctx, domain.ManualJob{Queue: "thumbnailGeneration", Name: "AssetGenerateThumbnails", Data: domain.ManualJobData{ID: row.ID}})
		if err != nil {
			return i, err
		}
	}
	return len(rows), nil
}
