package selection

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestAlbumSnapshot(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	for _, tc := range []struct {
		name, kind string
		want       int
	}{
		{"whole", "", 505}, {"photos", "IMAGE", 253}, {"video", "VIDEO", 252},
		{"change", "", 0}, {"duplicate", "", 0}, {"unsupported", "", 0}, {"truncated", "", 0}, {"badpage", "", 0}, {"empty", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/albums/"+id {
					reads++
					n := 505
					if tc.name == "change" && reads > 1 {
						n++
					}
					if tc.name == "empty" {
						n = 0
					}
					fmt.Fprintf(w, `{"id":%q,"assetCount":%d}`, id, n)
					return
				}
				var args map[string]any
				if r.URL.Path != "/api/search/metadata" || json.NewDecoder(r.Body).Decode(&args) != nil || len(args) != 3 || fmt.Sprint(args["albumIds"]) != "["+id+"]" {
					t.Error("unexpected filter")
					http.Error(w, "filter", 400)
					return
				}
				page, size := int(args["page"].(float64)), int(args["size"].(float64))
				res := Results{}
				for i := (page - 1) * size; i < page*size && i < 505 && tc.name != "empty"; i++ {
					a := Item{ID: fmt.Sprintf("10000000-0000-4000-8000-%012d", i), Type: "IMAGE", OriginalFileName: "sample.jpg"}
					if i%2 == 1 {
						a.Type = "VIDEO"
						a.OriginalFileName = "sample.mov"
					}
					if i == 504 && tc.name == "unsupported" {
						a.OriginalFileName = "bad.xyz"
					}
					if i == 504 && tc.name == "duplicate" {
						a.ID = "10000000-0000-4000-8000-000000000000"
					}
					res.Items = append(res.Items, a)
				}
				if page*size < 505 && tc.name != "truncated" && tc.name != "empty" {
					res.NextPage = strconv.Itoa(page + 1)
				}
				if tc.name == "badpage" {
					res.NextPage = "1"
				}
				json.NewEncoder(w).Encode(map[string]Results{"assets": res})
			}))
			defer server.Close()
			ids, err := (Client{server.URL, "test"}).AlbumSnapshot(context.Background(), id, tc.kind)
			if len(ids) != tc.want || (err != nil) != (tc.want == 0) {
				t.Fatalf("count=%d error=%v", len(ids), err)
			}
			if tc.want > 0 && (reads != 2 || ids[len(ids)-1] != fmt.Sprintf("10000000-0000-4000-8000-%012d", map[string]int{"": 504, "IMAGE": 504, "VIDEO": 503}[tc.kind])) {
				t.Fatal("incomplete snapshot")
			}
		})
	}
}
