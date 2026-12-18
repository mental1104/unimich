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
	"runtime"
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
		case "/api/assets/" + id + "/video/playback":
			if r.Header.Get("Range") != "bytes=0-1" {
				t.Error("missing range")
			}
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Range", "bytes 0-1/5")
			w.WriteHeader(206)
			fmt.Fprint(w, "ab")
		case "/api/assets/" + id + "/thumbnail":
			w.Write([]byte("\xff\xd8\xff"))
		case "/api/assets/" + id:
			hash := sha1.Sum([]byte("original"))
			fmt.Fprintf(w, `{"id":%q,"originalFileName":"a.mov","originalPath":"/mnt/synology-photos/a.mov","checksum":%q}`, id, base64.StdEncoding.EncodeToString(hash[:]))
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
	mount, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	sent := 0
	handler := picker(client, root, "resolve", host, "/secret/", func(dir, app string) error {
		sent++
		if app != "resolve" || filepath.Dir(filepath.Dir(dir)) != root {
			t.Error(dir, app)
		}
		data, err := os.ReadFile(filepath.Join(dir, "selection.tsv"))
		if err != nil || string(data) != id+"\tMedia/"+id+"/a.mov\n" {
			t.Fatal(string(data), err)
		}
		return nil
	}, func() (string, error) { return mount, nil })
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
	request("/secret/preview/"+id, "", origin, 404)
	request("/secret/search", `{"Page":1}`, "https://invalid.example", 404)
	request("/secret/search", `{"Page":1}`, origin, 200)
	result := request("/secret/search", `{"Page":2,"Query":"海边","Favorite":true,"Type":"VIDEO","Album":"`+other+`"}`, origin, 200)
	if !strings.Contains(result, `"NextPage":"3"`) {
		t.Fatal(result)
	}
	request("/secret/thumb/"+id, "", origin, 200)
	request("/secret/send", `["`+other+`"]`, origin, 400)
	req := httptest.NewRequest("GET", origin+"/secret/preview/"+id+".mp4", nil)
	req.Header.Set("Range", "bytes=0-1")
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, req)
	if out.Code != 206 || out.Body.String() != "ab" || out.Header().Get("Content-Range") != "bytes 0-1/5" {
		t.Fatal("preview range failed")
	}
	ids := fmt.Sprintf("[%q]", id)
	request("/secret/prepare", ids, "https://invalid.example", 404)
	for _, target := range []string{"affinity", "other"} {
		req := httptest.NewRequest("POST", origin+"/secret/prepare", strings.NewReader(ids))
		req.Header.Set("Origin", origin)
		req.Header.Set("X-Unimich-Target", target)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		if out.Code != 400 {
			t.Fatal("accepted wrong target", target)
		}
	}
	if downloads.Load() != 0 {
		t.Fatal("download before selection")
	}

	if runtime.GOOS == "windows" {
		request("/secret/send", ids, origin, 400)
		request("/secret/prepare", ids, origin, 502)
	} else {
		request("/secret/send", ids, origin, 502)
	}
	if downloads.Load() != 0 || sent != 0 {
		t.Fatal("unexpected fallback")
	}
	if err := os.WriteFile(filepath.Join(mount, id+".mov"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	unc, err := client.NetworkFiles([]string{id}, mount)
	if err != nil || len(unc) != 1 || unc[0] != filepath.Join(mount, id+".mov") {
		t.Fatal(unc, err)
	}
	paths := request("/secret/prepare", ids, origin, 200)
	if runtime.GOOS == "windows" {
		want, _ := json.Marshal(unc)
		if strings.TrimSpace(paths) != string(want) || downloads.Load() != 0 {
			t.Fatal("invalid Resolve reference")
		}
		return
	}
	var files []string
	if json.Unmarshal([]byte(paths), &files) != nil || len(files) != 1 || filepath.Base(files[0]) != "a.mov" || request("/secret/prepare", ids, origin, 200) != paths || sent != 0 {
		t.Fatal("invalid drag selection")
	}
	if info, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(files[0]))), "Exports")); err != nil || !info.IsDir() {
		t.Fatal("missing export directory for Resolve drag", err)
	}
	request("/secret/send", `["`+id+`"]`, origin, 200)
	if target, err := os.Readlink(files[0]); err != nil || target != filepath.Join(mount, id+".mov") {
		t.Fatal("not a reference", err)
	}
	if downloads.Load() != 0 || sent != 1 {
		t.Fatal("incorrect handoff count")
	}
}

func TestAlbumPlan(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS picker")
	}
	const album = "00000000-0000-4000-8000-000000000001"
	const photo = "00000000-0000-4000-8000-000000000002"
	const movie = "00000000-0000-4000-8000-000000000003"
	var changed atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/albums/" + album:
			fmt.Fprintf(w, `{"id":%q,"assetCount":2}`, album)
		case "/api/search/metadata":
			id := movie
			if changed.Load() {
				id = "00000000-0000-4000-8000-000000000004"
			}
			fmt.Fprintf(w, `{"assets":{"items":[{"id":%q,"type":"IMAGE","originalFileName":"a.jpg"},{"id":%q,"type":"VIDEO","originalFileName":"b.mov"}]}}`, photo, id)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer upstream.Close()
	client, err := selection.Connect(upstream.URL, strings.NewReader("fixture-private"))
	if err != nil {
		t.Fatal(err)
	}
	const host = "127.0.0.1:4444"
	handler := picker(client, t.TempDir(), "resolve", host, "/test/", nil, func() (string, error) { t.Fatal("unexpected NAS access"); return "", nil })
	post := func(path, target, digest string, status int) string {
		b, _ := json.Marshal(map[string]string{"Album": album, "Type": "VIDEO", "Digest": digest})
		req := httptest.NewRequest("POST", "http://"+host+"/test/"+path, strings.NewReader(string(b)))
		req.Header.Set("Origin", "http://"+host)
		req.Header.Set("X-Unimich-Target", target)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		if out.Code != status {
			t.Fatal(path, out.Code, out.Body.String())
		}
		return out.Body.String()
	}
	for _, tc := range []struct{ target, kind, id string }{{"resolve", "VIDEO", movie}, {"lightroom", "IMAGE", photo}} {
		var result struct {
			Count  int
			Digest string
		}
		if err := json.Unmarshal([]byte(post("album-plan", tc.target, "", 200)), &result); err != nil || result.Count != 1 || result.Digest != albumDigest(tc.target, album, tc.kind, []string{tc.id}) {
			t.Fatal(err, result)
		}
	}
	post("send-album", "resolve", "", 409)
	changed.Store(true)
	post("send-album", "resolve", albumDigest("resolve", album, "VIDEO", []string{movie}), 409)
}
