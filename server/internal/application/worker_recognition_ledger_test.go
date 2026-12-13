package application

import (
	"context"
	"errors"
	"testing"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type recognitionLedgerFixture struct {
	ports.WorkerFacialRecognitionStore
	ports.WorkerFacialRecognitionJobs
	matches  int
	enabled  bool
	deferred bool
	written  string
	writeErr error
}

func (f *recognitionLedgerFixture) WithWorkerFacialRecognitionLock(_ context.Context, run func() error) error {
	return run()
}
func (f *recognitionLedgerFixture) WorkerFacialRecognitionPolicy(context.Context, bool) (ports.WorkerFacialRecognitionPolicy, error) {
	return ports.WorkerFacialRecognitionPolicy{Enabled: f.enabled, MinFaces: 3}, nil
}
func (f *recognitionLedgerFixture) WorkerRecognitionFace(context.Context, string) (*ports.WorkerRecognitionFace, error) {
	embedding := "vector"
	return &ports.WorkerRecognitionFace{SourceType: "machine-learning", Embedding: &embedding, Asset: &ports.WorkerRecognitionAsset{Visibility: "timeline"}}, nil
}
func (f *recognitionLedgerFixture) SearchWorkerRecognitionFaces(context.Context, ports.WorkerRecognitionSearch) ([]ports.WorkerRecognitionMatch, error) {
	if f.matches < 0 {
		return nil, errors.New("search failed")
	}
	return make([]ports.WorkerRecognitionMatch, f.matches), nil
}
func (f *recognitionLedgerFixture) DeferWorkerRecognitionFace(context.Context, string) error {
	f.deferred = true
	return nil
}
func (f *recognitionLedgerFixture) RecordWorkerRecognition(_ context.Context, _ string, status string) error {
	f.written = status
	return f.writeErr
}

func TestRecognitionLedger(t *testing.T) {
	for _, tc := range []struct {
		name         string
		matches      int
		data, status string
		fail         bool
	}{
		{"no match", 1, `{"id":"face"}`, "completed", false},
		{"defer", 2, `{"id":"face"}`, "queued", false},
		{"final unmatched", 2, `{"id":"face","deferred":true}`, "completed", false},
		{"disabled", 1, `{"id":"face"}`, "", false},
		{"query failure", -1, `{"id":"face"}`, "failed", true},
		{"ledger unavailable", 1, `{"id":"face"}`, "completed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &recognitionLedgerFixture{enabled: tc.name != "disabled", matches: tc.matches}
			if tc.name == "ledger unavailable" {
				f.writeErr = errors.New("write failed")
			}
			w := NewWorkerFacialRecognition(f, f, f, nil, nil)
			out, err := w.HandleWorkerJob(context.Background(), ports.QueuedJob{Name: "FacialRecognition", Queue: "facialRecognition", Data: []byte(tc.data)})
			if (err != nil) != tc.fail || (!tc.fail && out != domain.WorkerJobSkipped) || f.written != tc.status || f.deferred != (tc.status == "queued") {
				t.Fatalf("out=%s err=%v status=%s deferred=%v", out, err, f.written, f.deferred)
			}
		})
	}
}
