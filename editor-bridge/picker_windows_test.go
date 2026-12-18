package main

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mental1104/unimich/editor-bridge/selection"
)

func TestWindowsPhotoDelivery(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	data := []byte("fixture")
	hash := sha1.Sum(data)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/search/metadata":
			fmt.Fprintf(w, `{"assets":{"items":[{"id":%q,"type":"IMAGE","originalFileName":"样片.jpg"}]}}`, id)
		case "/api/assets/" + id:
			fmt.Fprintf(w, `{"id":%q,"originalFileName":"样片.jpg","checksum":%q}`, id, base64.StdEncoding.EncodeToString(hash[:]))
		case "/api/assets/" + id + "/original":
			w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	client, err := selection.Connect(api.URL, strings.NewReader("test"))
	if err != nil {
		t.Fatal(err)
	}
	mount := t.TempDir()
	source := filepath.Join(mount, id+".jpg")
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	const host = "127.0.0.1:4567"
	h := picker(client, t.TempDir(), "resolve", host, "/key/", nil, func() (string, error) { return mount, nil })
	post := func(editor, path, body string) string {
		t.Helper()
		r := httptest.NewRequest("POST", "http://"+host+"/key/"+path, strings.NewReader(body))
		r.Header.Set("Origin", "http://"+host)
		r.Header.Set("X-Unimich-Target", editor)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(editor, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	for _, editor := range []string{"lightroom", "affinity"} {
		post(editor, "search", `{"Page":1}`)
		var paths []string
		if json.Unmarshal([]byte(post(editor, "prepare", fmt.Sprintf("[%q]", id))), &paths) != nil || len(paths) != 1 {
			t.Fatal(editor)
		}
		if editor == "lightroom" && paths[0] != source {
			t.Fatal("expected reference")
		}
		if editor == "affinity" && !strings.HasSuffix(paths[0], filepath.Join("Edits", id, "样片.jpg")) {
			t.Fatal("expected editing copy")
		}
		if b, err := os.ReadFile(paths[0]); err != nil || string(b) != string(data) {
			t.Fatal("data mismatch")
		}
	}
}

// 使用独立测试版窗口完成真实 WinForms 事件和本地 HTTP 往返。
func TestWindowsForm(t *testing.T) {
	exe := os.Getenv("UNIMICH_TEST_PICKER")
	if exe == "" {
		t.Skip("requires Windows test form")
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && (r.Header.Get("Origin") != "http://"+r.Host || r.Header.Get("X-Unimich-Target") == "") {
			t.Error("missing headers")
		}
		switch r.URL.Path {
		case "/test/target":
			fmt.Fprint(w, "resolve")
		case "/test/albums":
			fmt.Fprint(w, `[{"ID":"a","AlbumName":"测试相簿"}]`)
		case "/test/search":
			fmt.Fprint(w, `{"Items":[{"ID":"file","OriginalFileName":"样片.jpg","Supported":true}],"NextPage":"2"}`)
		case "/test/thumb/file":
			png.Encode(w, image.NewRGBA(image.Rect(0, 0, 24, 12)))
		case "/test/prepare":
			fmt.Fprint(w, `["C:\\Edits\\example.jpg"]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--session")
	cmd.Stdin = strings.NewReader(s.URL + "/test/\n")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
}
