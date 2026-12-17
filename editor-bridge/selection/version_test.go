package selection

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDraftVersion(t *testing.T) {
	const source = "00000000-0000-4000-8000-000000000001"
	const version = "00000000-0000-4000-8000-000000000002"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/fork/photo-edit-advice/assets/"+source+"/versions" || r.Header.Get("x-api-key") != "test" {
			t.Error("bad request")
		}
		file, h, e := r.FormFile("file")
		if e != nil {
			t.Error(e)
			return
		}
		defer file.Close()
		content, _ := io.ReadAll(file)
		note := "Affinity"
		if h.Filename == "lr.jpg" {
			note = "Lightroom Classic"
		}
		if string(content) != "image" || r.FormValue("editor") != "other" || r.FormValue("note") != note {
			t.Error("bad content")
		}
		id := source
		if h.Filename == "wrong.png" {
			id = version
		}
		w.WriteHeader(201)
		fmt.Fprintf(w, `{"assetId":%q,"id":%q,"kind":"upload"}`, id, version)
	}))
	defer server.Close()
	client := Client{server.URL, "test"}
	for _, name := range []string{"lr.jpg", "v2.png", "wrong.png", "../outside.png", "project.af", "invalid\n.png"} {
		id, err := client.DraftVersion(context.Background(), source, name, strings.NewReader("image"), name == "lr.jpg")
		if (err == nil) != (name == "v2.png" || name == "lr.jpg") || err == nil && id != version {
			t.Fatal(name, id, err)
		}
	}
}

func TestCommittedVersionReceipt(t *testing.T) {
	const source = "00000000-0000-4000-8000-000000000001"
	const version = "00000000-0000-4000-8000-000000000002"
	for _, tc := range []struct {
		asset, date        string
		committed, invalid bool
	}{
		{source, "null", false, false}, {source, `"2026-12-17T00:00:00Z"`, true, false}, {version, `"2026-12-17T00:00:00Z"`, false, true},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.Path != "/api/fork/photo-edit-advice/assets/"+source+"/versions/"+version {
				t.Error("unexpected version request")
			}
			fmt.Fprintf(w, `{"assetId":%q,"id":%q,"kind":"upload","committedAt":%s}`, tc.asset, version, tc.date)
		}))
		committed, err := (Client{server.URL, "test"}).VersionCommitted(context.Background(), source, version)
		server.Close()
		if committed != tc.committed || (err != nil) != tc.invalid {
			t.Fatal(committed, err)
		}
	}
}
