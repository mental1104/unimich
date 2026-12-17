package selection

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestRawDelivery(t *testing.T) {
	const jpg = "10000000-0000-4000-8000-000000000001"
	const nef = "10000000-0000-4000-8000-000000000002"
	const other = "10000000-0000-4000-8000-000000000003"
	a := Item{ID: jpg, OriginalFileName: "shifted.JPG", Type: "IMAGE", Stack: &StackInfo{other, jpg}, FileCreatedAt: "2026-01-01T08:00:00.070+08:00"}
	b := a
	b.ID = nef
	b.OriginalFileName = "different.NEF"
	b.FileCreatedAt = "2026-01-01T00:00:00.070Z"
	c := b
	c.ID = other
	different := c
	different.Stack = &StackInfo{jpg, jpg}
	later := c
	later.FileCreatedAt = "2026-01-01T00:00:00.071Z"
	offline := b
	offline.IsOffline = true
	for _, tc := range []struct {
		name         string
		enabled      bool
		input, found []Item
		want         []string
		raw          int
	}{
		{"paired", true, []Item{a}, []Item{a, b, different, later}, []string{nef}, 1},
		{"both", true, []Item{a, b}, []Item{b}, []string{nef}, 1},
		{"off", false, []Item{a, b}, nil, []string{jpg, nef}, 1},
		{"ambiguous", true, []Item{a}, []Item{b, c}, []string{jpg}, 0},
		{"unrelated", true, []Item{a}, []Item{different, later}, []string{jpg}, 0},
		{"offline", true, []Item{a}, []Item{offline}, []string{jpg}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !tc.enabled || r.URL.Path != "/api/search/metadata" || r.Method != "POST" {
					t.Error("unexpected request")
				}
				json.NewEncoder(w).Encode(map[string]Results{"assets": {Items: tc.found}})
			}))
			defer srv.Close()
			ids, count, err := (Client{srv.URL, "test"}).DeliveryIDs(t.Context(), tc.input, tc.enabled)
			if err != nil || !slices.Equal(ids, tc.want) || count != tc.raw {
				t.Fatal(ids, count, err)
			}
		})
	}
}
