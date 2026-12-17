package application

import (
	"github.com/mental1104/immich/server/internal/domain"
	"slices"
	"testing"
)

func TestCropRecipe(t *testing.T) {
	crop := domain.AssetEdit{Action: "crop", Parameters: []byte(`{"x":2,"y":5,"width":900,"height":600}`)}
	turn := domain.AssetEdit{Action: "rotate", Parameters: []byte(`{"angle":90}`)}
	flip := domain.AssetEdit{Action: "mirror", Parameters: []byte(`{"axis":"horizontal"}`)}
	if args, e := cropArgs([]domain.AssetEdit{crop, turn, flip}); e != nil || !slices.Equal(args, []string{"2", "5", "900", "600", "90", "horizontal"}) {
		t.Fatal(args, e)
	}
	for _, r := range [][]domain.AssetEdit{nil, {turn, crop}, {crop, crop}, {{Action: "crop", Parameters: []byte(`{"width":-1,"height":2}`)}}, {crop, {Action: "rotate", Parameters: []byte(`{"angle":45}`)}}} {
		if _, err := cropArgs(r); err == nil {
			t.Fatal("accepted invalid crop")
		}
	}
}

func TestCropVersionID(t *testing.T) {
	id := func(checksum, recipe string) string {
		return cropVersionID(photoOriginalOperationID("asset", checksum, recipe))
	}
	v := id("source", "crop")
	if len(v) != 36 || v[14] != '4' || !slices.Contains([]byte("89ab"), v[19]) || v != id("source", "crop") || v == id("other", "crop") || v == id("source", "mirror") {
		t.Fatal(v)
	}
}
