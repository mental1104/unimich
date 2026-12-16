package selection

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPreviewFallback(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	for _, mode := range []string{"playlist", "relative", "foreign"} {
		t.Run(mode, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Range") != "bytes=0-1" || r.Header.Get("x-api-key") != "fixture" {
					t.Error("request lost range or authorization")
				}
				switch r.URL.Path {
				case "/api/assets/" + id + "/video/playback":
					switch mode {
					case "playlist":
						w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
						fmt.Fprint(w, "#EXTM3U")
					case "relative":
						w.Header().Set("Location", "original?")
						w.WriteHeader(302)
					case "foreign":
						w.Header().Set("Location", "https://invalid.example/api/assets/"+id+"/original")
						w.WriteHeader(302)
					}
				case "/api/assets/" + id + "/original":
					w.Header().Set("Content-Type", "video/quicktime")
					w.WriteHeader(206)
					fmt.Fprint(w, "ok")
				default:
					t.Error("unexpected request")
					w.WriteHeader(400)
				}
			}))
			defer upstream.Close()
			c, err := Connect(upstream.URL, strings.NewReader("fixture"))
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			err = c.Preview(context.Background(), id, true, "bytes=0-1", w)
			if mode == "foreign" {
				if err == nil || w.Body.Len() != 0 {
					t.Fatal("unsafe redirect")
				}
				return
			}
			if err != nil || w.Code != 206 || w.Body.String() != "ok" {
				t.Fatal(err, w.Code)
			}
		})
	}
}
