package application

import (
	"context"
	"errors"
	"testing"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type pendingCorrectionRecorder struct {
	ports.SearchPresetStore
	calls int
}

func (r *pendingCorrectionRecorder) CorrectPending(_ context.Context, user, preset string, c domain.PendingCorrection) (domain.PendingPlan, error) {
	r.calls++
	if user != "owner" || preset != "rule" || c.AssetID != "image" || c.Action != "directory" {
		return domain.PendingPlan{}, errors.New("unexpected correction request")
	}
	return domain.PendingPlan{Applied: c.Confirm != ""}, nil
}

func TestPendingCorrectionRequiresAdminSession(t *testing.T) {
	store := &pendingCorrectionRecorder{}
	service := NewSearchPresets(store)
	admin := domain.User{ID: "owner", IsAdmin: true}
	session := &domain.Session{UserID: admin.ID}
	for _, confirm := range []string{"", "proof"} {
		command := domain.PendingCorrection{AssetID: "image", Action: "directory", Confirm: confirm}
		before := store.calls
		for _, actor := range []domain.Actor{
			{User: admin},
			{User: domain.User{ID: "owner"}, Session: session},
			{User: admin, Session: session, Key: &domain.APIKey{}},
			{User: admin, Session: session, SharedLink: &domain.SharedLink{}},
		} {
			_, err := service.CorrectPending(t.Context(), actor, "rule", command)
			var f *domain.Fault
			if !errors.As(err, &f) || f.Kind != domain.Forbidden || store.calls != before {
				t.Fatalf("invalid session reached storage: %v", err)
			}
		}
		plan, err := service.CorrectPending(t.Context(), domain.Actor{User: admin, Session: session}, "rule", command)
		if err != nil || plan.Applied != (confirm != "") || store.calls != before+1 {
			t.Fatalf("owner request: %+v %v", plan, err)
		}
	}
}
