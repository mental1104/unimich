package main

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mental1104/unimich/editor-bridge/selection"
)

func TestPicker(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	const other = "00000000-0000-4000-8000-000000000002"
	const host = "127.0.0.1:4444"
	const origin = "http://" + host
	const key = "fixture-private"
	var downloads atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != key {
			t.Error("missing key")
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/search/smart", "/api/search/metadata":
			var args map[string]any
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&args) != nil {
				t.Error("bad search")
			}
			if r.URL.Path == "/api/search/smart" && (args["query"] != "海边" || args["isFavorite"] != true || args["page"] != float64(2) || args["type"] != "VIDEO" || fmt.Sprint(args["albumIds"]) != "["+other+"]") {
				t.Error(args)
			}
			fmt.Fprintf(w, `{"assets":{"items":[{"id":%q,"type":"VIDEO","originalFileName":"a.mov","originalPath":"do-not-expose"}],"nextPage":"3"}}`, id)
		case "/api/assets/" + id + "/thumbnail":
			w.Write([]byte("\xff\xd8\xff"))
		case "/api/assets/" + id:
			hash := sha1.Sum([]byte("original"))
			fmt.Fprintf(w, `{"id":%q,"originalFileName":"a.mov","checksum":%q}`, id, base64.StdEncoding.EncodeToString(hash[:]))
		case "/api/assets/" + id + "/original":
			downloads.Add(1)
			fmt.Fprint(w, "original")
		default:
			t.Error("unexpected path", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer upstream.Close()
	client, err := selection.Connect(upstream.URL, strings.NewReader(key))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	sent := 0
	handler := picker(client, root, "resolve", host, "/secret/", func(dir, app string) error {
		sent++
		if app != "resolve" || filepath.Dir(dir) != root {
			t.Error(dir, app)
		}
		data, err := os.ReadFile(filepath.Join(dir, "selection.tsv"))
		if err != nil || string(data) != id+"\tMedia/"+id+"/a.mov\n" {
			t.Fatal(string(data), err)
		}
		return nil
	})
	request := func(path, body, from string, status int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		req.Header.Set("Origin", from)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		result := out.Body.String()
		if out.Code != status || strings.Contains(result, key) || strings.Contains(result, "do-not-expose") {
			t.Fatal(path, out.Code, result)
		}
		return result
	}
	request("/", "", origin, 404)
	request("/secret/search", `{"Page":1}`, "https://invalid.example", 404)
	request("/secret/search", `{"Page":1}`, origin, 200)
	result := request("/secret/search", `{"Page":2,"Query":"海边","Favorite":true,"Type":"VIDEO","Album":"`+other+`"}`, origin, 200)
	if !strings.Contains(result, `"NextPage":"3"`) {
		t.Fatal(result)
	}
	request("/secret/thumb/"+id, "", origin, 200)
	request("/secret/send", `["`+other+`"]`, origin, 400)
	if downloads.Load() != 0 {
		t.Fatal("download before selection")
	}
	request("/secret/send", `["`+id+`"]`, origin, 200)
	if downloads.Load() != 1 || sent != 1 {
		t.Fatal("incorrect handoff count")
	}
}
