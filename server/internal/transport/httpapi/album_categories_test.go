package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type exclusionRecorder struct {
	ports.AlbumCategoryStore
	user, key string
	enabled   bool
	calls     int
}

func (s *exclusionRecorder) SetTimelineExclusion(_ context.Context, user, key string, enabled bool) (bool, error) {
	s.user, s.key, s.enabled = user, key, enabled
	s.calls++
	return true, nil
}

func TestTimelineExclusionWrite(t *testing.T) {
	const id = "ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"
	actor := domain.Actor{User: domain.User{ID: "d48d65cd-72e5-48c6-b113-cbe3baf5a4cb"}}
	for _, key := range []string{id, "smart:" + id} {
		for _, enabled := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/%t", key, enabled), func(t *testing.T) {
				store := &exclusionRecorder{}
				s := Server{categories: application.NewAlbumCategories(store)}
				body := fmt.Sprintf(`{"method":"PUT","key":%q,"enabled":%t}`, key, enabled)
				r := httptest.NewRequest(http.MethodPut, "/api/fork/album-categories/timeline-exclusion", strings.NewReader(body))
				w := httptest.NewRecorder()
				if err := s.categoryExclusion(w, r, actor); err != nil {
					t.Fatal(err)
				}
				if w.Code != http.StatusNoContent || store.calls != 1 || store.user != actor.User.ID || store.key != key || store.enabled != enabled {
					t.Fatalf("status %d, write %+v", w.Code, store)
				}
			})
		}
	}
}
