package application

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
)

type captionStore struct {
	ports.AssetReadStore
	allowed bool
	reads   int
}

func (s *captionStore) CanReadMedia(_ context.Context, user, id string, _ bool) (bool, error) {
	return s.allowed && user == "viewer" && id == "video", nil
}
func (s *captionStore) AssetCaptions(context.Context, string) ([]domain.SpeechMatch, error) {
	s.reads++
	return []domain.SpeechMatch{{StartMS: 123, EndMS: 987, Text: "test"}}, nil
}
func TestCaptionAccess(t *testing.T) {
	store := &captionStore{}
	service := NewAssetRead(store, nil, nil)
	actor := domain.Actor{User: domain.User{ID: "viewer"}}
	if _, err := service.Captions(t.Context(), actor, "video"); err == nil {
		t.Fatal("unauthorized read")
	}
	store.allowed = true
	if _, err := service.Captions(t.Context(), domain.Actor{SharedLink: &domain.SharedLink{}}, "video"); err == nil {
		t.Fatal("public read")
	}
	got, err := service.Captions(t.Context(), actor, "video")
	if err != nil || store.reads != 1 || len(got) != 1 || got[0].StartMS != 123 || got[0].EndMS != 987 {
		t.Fatalf("reads=%d got=%v err=%v", store.reads, got, err)
	}
}
