package httpapi

import (
	"context"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCollectionInvalidScopes(t *testing.T) {
	for _, body := range []string{`{"page":1,"shuffleSeed":1}`, `{"page":2,"mode":"latestPhotos"}`, `{"page":1,"mode":"latestCover","albumIds":[]}`, `{"page":1,"mode":"latestPhotos","rules":[]}`, `{}`, `{"page":1,"albumIds":[]}`, `{"page":1,"excludedIds":["invalid"]}`, `{"page":1,"rules":[{"query":"test"}]}`, `{"page":1,"rules":[{"filter":{"invalid":{}}}]}`, `{"page":1,"albumIds":["ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"],"rules":[{}]}`} {
		r := httptest.NewRequest("POST", "/api/fork/search/collection", strings.NewReader(body))
		if err := new(Server).searchCollection(httptest.NewRecorder(), r, domain.Actor{}); err == nil {
			t.Fatal(body)
		}
	}
}

type collectionRecorder struct {
	ports.SearchStore
	query domain.CollectionSearch
}

func (s *collectionRecorder) SearchCollection(_ context.Context, _ string, q domain.CollectionSearch) (domain.SearchPage, int64, error) {
	s.query = q
	return domain.SearchPage{}, 0, nil
}

func TestCollectionWebRequests(t *testing.T) {
	const id = "ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"
	for _, tc := range []struct{ name, body string }{
		{"shuffle", `{"albumIds":["` + id + `"],"page":2,"shuffleSeed":4294967295}`},
		{"latestCovers", `{"page":1,"mode":"latestCovers"}`},
		{"latestCover", `{"page":1,"mode":"latestCover"}`},
		{"latestPhotos", `{"page":1,"mode":"latestPhotos"}`},
		{"flat", `{"albumIds":["` + id + `"],"page":2}`},
		{"pending", `{"rules":[{"visibility":"timeline","withExif":true,"isFavorite":true},{"filter":{"visibility":{"eq":"timeline"},"type":{"eq":"VIDEO"}},"withExif":true}],"excludedIds":["` + id + `"],"page":1}`},
		{"empty", `{"rules":[],"excludedIds":[],"page":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &collectionRecorder{}
			s := &Server{search: application.NewSearch(store, nil)}
			r := httptest.NewRequest("POST", "/api/fork/search/collection", strings.NewReader(tc.body))
			w := httptest.NewRecorder()
			if err := s.searchCollection(w, r, domain.Actor{}); err != nil {
				t.Fatal(err)
			}
			q := store.query
			if w.Code != 200 || !strings.Contains(w.Body.String(), `"items":[]`) {
				t.Fatal(w.Body.String())
			}
			switch tc.name {
			case "shuffle":
				if q.ShuffleSeed == nil || *q.ShuffleSeed != 4294967295 || q.Page != 2 {
					t.Fatal(q)
				}
			case "latestCovers", "latestCover", "latestPhotos":
				if q.Mode != tc.name || !strings.Contains(w.Body.String(), `"total":0`) {
					t.Fatal(q, w.Body.String())
				}
			case "flat":
				if q.Page != 2 || len(q.AlbumIDs) != 1 || q.AlbumIDs[0] != id {
					t.Fatal(q)
				}
			case "pending":
				if q.Page != 1 || q.AlbumIDs != nil || len(q.ExcludedIDs) != 1 || q.ExcludedIDs[0] != id || len(q.Legacy) != 1 || len(q.Legacy[0].Terms) != 1 || !q.Legacy[0].Terms[0].Flag || len(q.Structured) != 1 || len(q.Structured[0].Filter.Conditions) != 2 {
					t.Fatal(q)
				}
			case "empty":
				if q.Page != 1 || q.AlbumIDs != nil || len(q.ExcludedIDs)+len(q.Legacy)+len(q.Structured) != 0 {
					t.Fatal(q)
				}
			}
		})
	}
}

func TestCollectionSplitRequests(t *testing.T) {
	for _, mode := range []string{"page", "count", "bad"} {
		store := &collectionRecorder{}
		s := &Server{search: application.NewSearch(store, nil)}
		r := httptest.NewRequest("POST", "/api/fork/search/collection", strings.NewReader(`{"page":1,"mode":"`+mode+`","rules":[]}`))
		w := httptest.NewRecorder()
		err := s.searchCollection(w, r, domain.Actor{})
		if mode == "bad" {
			if err == nil {
				t.Fatal("unknown mode accepted")
			}
			continue
		}
		body := w.Body.String()
		if err != nil || store.query.Mode != mode || strings.Contains(body, `"total"`) != (mode == "count") || strings.Contains(body, `"items"`) != (mode == "page") {
			t.Fatalf("%s: %v %s", mode, err, body)
		}
	}
}

func TestAlbumRatingFilters(t *testing.T) {
	const id = "ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"
	for _, value := range []string{"5,4,3,0", "0", "1,2", "", "1,1", "-1", "6", "1,", "10"} {
		valid := value == "5,4,3,0" || value == "0" || value == "1,2"
		for _, detail := range []bool{true, false} {
			req := httptest.NewRequest("GET", "/?albumId="+id+"&timeBucket=2026-12-01&albumRatings="+value, nil)
			q, _, err := timelineQuery(req, detail)
			if (err == nil) != valid || (valid && len(q.AlbumRatings) != len(strings.Split(value, ","))) {
				t.Fatal(value, q, err)
			}
		}
		store := &collectionRecorder{}
		s := &Server{search: application.NewSearch(store, nil)}
		req := httptest.NewRequest("POST", "/api/fork/search/collection", strings.NewReader(`{"albumIds":["`+id+`"],"page":2,"albumRatings":"`+value+`"}`))
		err := s.searchCollection(httptest.NewRecorder(), req, domain.Actor{})
		if (err == nil) != valid || (valid && len(store.query.AlbumRatings) != len(strings.Split(value, ","))) {
			t.Fatal(value, store.query, err)
		}
	}
}

func TestBrowseRatings(t *testing.T) {
	for _, invalid := range []string{"ratings=", "ratings=0,0", "ratings=1&ratings=2", "ratings=6", "ratings=0&albumRatings=1"} {
		if _, _, err := timelineQuery(httptest.NewRequest("GET", "/?"+invalid, nil), false); err == nil {
			t.Fatal(invalid)
		}
	}
	for _, detail := range []bool{true, false} {
		q, _, err := timelineQuery(httptest.NewRequest("GET", "/?ratings=5,4,3,0&timeBucket=2026-01", nil), detail)
		if err != nil || len(q.Ratings) != 4 || q.Ratings[3] != 0 {
			t.Fatal(q, err)
		}
	}
}

func TestCollectionCoverRatios(t *testing.T) {
	for _, ratio := range []string{"1.6", "0", "5", "1,2", ""} {
		store := &collectionRecorder{}
		s := &Server{search: application.NewSearch(store, nil)}
		r := httptest.NewRequest("POST", "/api/fork/search/collection", strings.NewReader(`{"mode":"themeCovers","page":1,"albumIds":["ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"],"coverRatios":[`+ratio+`]}`))
		err := s.searchCollection(httptest.NewRecorder(), r, domain.Actor{})
		if (err == nil) != (ratio == "1.6") || (err == nil && len(store.query.CoverRatios) != 1) {
			t.Fatal(ratio, err)
		}
	}
}

func TestAlbumBrowseSearch(t *testing.T) {
	for _, suffix := range []string{"", `,"filter":{"model":{"eq":"Camera"}}`} {
		q, err := parseSmartRequest([]byte(`{"query":"city","forkAlbumBrowse":{"ratings":"5,0","media":"VIDEO","favorites":true,"order":"random","shuffleSeed":42}`+suffix+"}"), false)
		if err != nil {
			t.Fatal(err)
		}
		b := q.Legacy.Browse
		if suffix != "" {
			b = q.Structured.Browse
		}
		if b.Order != "random" || b.ShuffleSeed == nil || *b.ShuffleSeed != 42 || !b.Favorites || b.Media != "VIDEO" || len(b.Ratings) != 2 || b.Ratings[0] != 5 || b.Ratings[1] != 0 {
			t.Fatalf("lost browse filter: %+v", b)
		}
	}
	for _, bad := range []string{`{"order":"random"}`, `{"order":"oldest","shuffleSeed":1}`, `{"ratings":"5,5"}`, `{"ratings":"6"}`, `{"media":"OTHER"}`, `null`} {
		if _, err := parseAlbumBrowse([]byte(bad)); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}

func TestAlbumBrowseRejectsSharedLinks(t *testing.T) {
	for _, body := range []string{`{"forkAlbumBrowse":{"favorites":true}}`, `{"filter":{},"forkAlbumBrowse":{"ratings":"5"}}`} {
		r := httptest.NewRequest("POST", "/api/search/metadata", strings.NewReader(body))
		if err := (&Server{}).searchMetadata(httptest.NewRecorder(), r, domain.Actor{SharedLink: &domain.SharedLink{}}); err == nil {
			t.Fatal("shared link accepted private album filter")
		}
	}
}

func TestTimelineExclusionInput(t *testing.T) {
	const id = "ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"
	for _, body := range []string{`{"albumIds":["bad"]}`, `{"excludedIds":["bad"]}`, `{"rules":[{"query":"text"}]}`, `{"rules":[{"albumIds":["` + id + `"]}]}`} {
		if _, err := parseTimelineExclusions([]byte(body)); err == nil {
			t.Fatal(body)
		}
	}
	for _, path := range []string{"/api/fork/timeline/buckets", "/api/fork/timeline/bucket?timeBucket=2025-01-01"} {
		r := httptest.NewRequest("POST", path, strings.NewReader(`{"albumIds":["`+id+`"],"rules":[{"city":"Kyoto","withExif":true,"visibility":"timeline"}]}`))
		q, _, err := timelineQuery(r, strings.Contains(path, "?"))
		if err != nil || q.Exclusions == nil || len(q.Exclusions.Legacy) != 1 || len(q.Exclusions.AlbumIDs) != 1 {
			t.Fatalf("%+v %v", q, err)
		}
	}
	for _, body := range []string{`{"key":"smart:invalid","enabled":true}`, `{"key":"` + id + `"}`} {
		if err := new(Server).categoryExclusion(httptest.NewRecorder(), httptest.NewRequest("PUT", "/", strings.NewReader(body)), domain.Actor{}); err == nil {
			t.Fatal(body)
		}
	}
}

func TestCollectionCoverIDs(t *testing.T) {
	for _, tc := range []struct {
		extra string
		valid bool
	}{
		{"", true}, {`,"albumIds":["ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"]`, true}, {`,"albumIds":[]`, false}, {`,"albumIds":["bad"]`, false}, {`,"albumRatings":"5"`, false}, {`,"coverRatios":[1.2]`, false},
	} {
		store := &collectionRecorder{}
		s := &Server{search: application.NewSearch(store, nil)}
		r := httptest.NewRequest("POST", "/api/fork/search/collection", strings.NewReader(`{"mode":"coverIds","page":1`+tc.extra+"}"))
		err := s.searchCollection(httptest.NewRecorder(), r, domain.Actor{})
		if (err == nil) != tc.valid || (tc.valid && store.query.Mode != "coverIds") {
			t.Fatal(tc, err)
		}
	}
}

func TestTimelineRandom(t *testing.T) {
	const id = "ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"
	for _, tc := range []struct {
		query, body string
		ok          bool
	}{
		{"personId=" + id, "{}", true}, {"albumId=" + id, "{}", true}, {"bbox=1,2,3,4", `{"selectedIds":["` + id + `"]}`, true},
		{"bbox=1,2,3,4", "{}", false}, {"bbox=1,2,3,4", `{"selectedIds":["bad"]}`, false}, {"", "{}", false},
	} {
		r := httptest.NewRequest("POST", "/api/fork/timeline/bucket?timeBucket=random&"+tc.query, strings.NewReader(tc.body))
		q, _, err := timelineQuery(r, true)
		if (err == nil && q.Random) != tc.ok {
			t.Fatal(tc, err)
		}
	}
}

func TestTimelineRandomCursor(t *testing.T) {
	for _, bad := range []string{`{}`, `{"seed":-1}`, `{"seed":4294967296}`, `{"seed":1,"after":"bad"}`} {
		if _, e := parseShuffleCursor([]byte(bad)); e == nil {
			t.Fatal(bad)
		}
	}
	const id = "ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"
	r := httptest.NewRequest("POST", "/api/fork/timeline/bucket?timeBucket=random&personId="+id, strings.NewReader(`{"forkShuffle":{"seed":0,"after":"`+id+`"}}`))
	q, _, e := timelineQuery(r, true)
	if e != nil || q.Shuffle == nil || q.Shuffle.After != id || q.Shuffle.Seed != 0 {
		t.Fatal(q, e)
	}
}

func TestWebPeopleTimelineExclusion(t *testing.T) {
	const body = `{"rules":[{"filter":{"personIds":{"any":["ed2ac309-bb72-46d5-b572-b7bd09a4ebcc","ed2ac309-bb72-46d5-b572-b7bd09a4ebcd"]},"type":{"eq":"IMAGE"}}}]}`
	q, err := parseTimelineExclusions([]byte(body))
	if err != nil || len(q.Structured) != 1 || len(q.Structured[0].Filter.Conditions) != 2 {
		t.Fatalf("person image rule: %+v %v", q, err)
	}
}
