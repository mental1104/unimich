package application

import (
	"github.com/mental1104/immich/server/internal/domain"
	"testing"
)

func TestWhiteBalanceMetadataReserved(t *testing.T) {
	ctx := t.Context()
	items := []domain.AssetMetadata{{Key: "fork.white-balance"}}
	store := &AssetMetadata{}
	if _, err := store.Upsert(ctx, domain.Actor{}, items, nil); err == nil {
		t.Fatal("upsert accepted")
	}
	if err := store.Delete(ctx, domain.Actor{}, items, nil); err == nil {
		t.Fatal("delete accepted")
	}
	if _, _, err := (&Media{}).Upload(ctx, domain.Actor{}, domain.MediaCreate{Metadata: []domain.Metadata{{Key: items[0].Key}}}); err == nil {
		t.Fatal("upload accepted")
	}
}
