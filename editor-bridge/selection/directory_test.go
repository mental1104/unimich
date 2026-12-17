package selection

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAlbumDirectory(t *testing.T) {
	for _, available := range []bool{true, false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.Header.Get("x-api-key") != "test" {
				t.Error("expected read-only request")
			}
			switch r.URL.Path {
			case "/api/albums":
				fmt.Fprint(w, `[{"id":"1","albumName":"One","customGroupName":" A "},{"id":"2","customGroupName":null},{"id":"3","customGroupName":"B"},{"id":"4","customGroupName":"Unknown"}]`)
			case "/api/fork/album-categories":
				if !available {
					http.NotFound(w, r)
					return
				}
				fmt.Fprint(w, `{"categories":[{"id":"empty","name":"Empty"},{"id":"b","name":"B"},{"id":"a","name":"A"}],"groups":[{"groupName":"A","categoryId":"a"},{"groupName":"B","categoryId":"b"},{"groupName":"","categoryId":"a"},{"groupName":"Unknown","categoryId":"deleted"}],"labels":{"A":"Trips"}}`)
			default:
				t.Errorf("unexpected path %s", r.URL.Path)
			}
		}))
		result, err := (Client{srv.URL, "test"}).Directory(context.Background())
		srv.Close()
		if err != nil || result.Unavailable == available {
			t.Fatal(err, result)
		}
		s := result.Sections
		if !available {
			if len(s) != 1 || s[0].Name != "默认分区" || len(s[0].Albums) != 4 {
				t.Fatal(s)
			}
			continue
		}
		if len(s) != 4 || s[1].ID != "empty" || s[1].Albums == nil || len(s[1].Albums) != 0 || s[1].HasGroups || !s[2].HasGroups {
			t.Fatal(s)
		}
		if s[0].ID != "" || s[0].Albums[0].ID != "4" || s[2].ID != "b" || s[3].ID != "a" || len(s[3].Albums) != 2 || s[3].Albums[0].CustomGroupName != "Trips" || s[3].Albums[1].ID != "2" {
			t.Fatal(s)
		}
	}
}
