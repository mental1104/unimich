package postgres

import (
	"github.com/mental1104/immich/server/internal/domain"
	"testing"
)

func TestAlbumCategoryOrder(t *testing.T) {
	categories := []domain.AlbumCategory{{ID: "new2"}, {ID: "a"}, {ID: "new1"}, {ID: "b"}}
	orderAlbumCategories(categories, "b,deleted,a")
	for i, want := range []string{"b", "a", "new2", "new1"} {
		if categories[i].ID != want {
			t.Fatal(categories)
		}
	}
}
