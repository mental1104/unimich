package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
	"time"
)

type videoStore struct{ ports.WorkerTimelineStore }

func (videoStore) WorkerTimelineAsset(context.Context, string) (*ports.WorkerTimelineAsset, error) {
	d := time.Now()
	return &ports.WorkerTimelineAsset{Type: "VIDEO", DateTimeOriginal: &d}, nil
}

type videoReader struct {
	ports.WorkerTimelineFiles
	present bool
	err     error
}

func (v videoReader) VideoOriginalDate(context.Context, string, string) (bool, error) {
	return v.present, v.err
}
func TestTimelineVideoDatabaseDateIsNotEvidence(t *testing.T) {
	for _, tc := range []struct {
		present bool
		err     error
		want    domain.WorkerJobOutcome
	}{{true, nil, domain.TimelineVideoPresent}, {false, nil, domain.TimelineVideoMissing}, {false, errors.New("read error"), ""}} {
		s := NewWorkerTimelineDate(videoStore{}, videoReader{present: tc.present, err: tc.err}, nil, "")
		got, err := s.FreezeWorkerTimelineDate(context.Background(), "video")
		if got != tc.want || err != tc.err {
			t.Fatal(got, err)
		}
	}
}

type confirmedVideoStore struct{ ports.WorkerTimelineStore }

func (confirmedVideoStore) StartTimelineTask(context.Context, string) (bool, error) {
	return false, nil
}
func TestTimelineConfirmedMessageDoesNotReadVideo(t *testing.T) {
	s := NewWorkerTimelineDate(confirmedVideoStore{}, nil, nil, "")
	got, err := s.HandleWorkerJob(context.Background(), ports.QueuedJob{Queue: "fork-timeline-date-freeze", Data: []byte(`{"id":"confirmed"}`)})
	if err != nil || got != domain.WorkerJobSkipped {
		t.Fatal(got, err)
	}
}
