package selection

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStage(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	const other = "00000000-0000-4000-8000-000000000002"
	data := []byte("original")
	digest := sha1.Sum(data)
	name := "山 01.jpg"
	checksum := base64.StdEncoding.EncodeToString(digest[:])
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "fixture" {
			w.WriteHeader(403)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/original") {
			w.Write(data)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"id": strings.TrimPrefix(r.URL.Path, "/api/assets/"), "originalFileName": name, "checksum": checksum})
	}))
	defer server.Close()
	s := Client{server.URL, "fixture"}
	dir := t.TempDir()
	root := filepath.Join(dir, "A")
	if err := s.Stage(root, []string{id, other}); err != nil {
		t.Fatal(err)
	}
	if err := s.Stage(root, []string{id}); err == nil {
		t.Fatal("overwrote existing selection")
	}
	next := filepath.Join(dir, "试片 B")
	if err := os.Rename(root, next); err != nil {
		t.Fatal(err)
	}
	batch, err := Read(next)
	paths := batch.Photos
	if err != nil || len(paths) != 2 || paths[0] != filepath.Join(next, "Media", id, name) || paths[0] == paths[1] {
		t.Fatal(paths, err)
	}
	reject := func(ids ...string) {
		t.Helper()
		if err := s.Stage(root, ids); err == nil {
			t.Fatal("accepted invalid selection")
		}
		if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("left partial selection")
		}
	}
	reject(id, id)
	reject("../invalid")
	s.key = "denied"
	reject(id)
	s.key = "fixture"
	name = "../escape.jpg"
	reject(id)
	name = "motion.mov"
	checksum = "wrong"
	reject(id)
}

func TestSelection(t *testing.T) {
	root := t.TempDir()
	id := "00000000-0000-4000-8000-000000000001"
	dir := filepath.Join(root, "Media", id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "clip.mov"), []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	write := func(rel string) {
		if err := os.WriteFile(filepath.Join(root, "selection.tsv"), []byte(id+"\t"+rel+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("Media/" + id + "/clip.mov")
	if p, err := Read(root); err != nil || len(p.Photos) != 0 || len(p.Lines) != 1 || p.Root != root {
		t.Fatal(p, err)
	}
	for _, rel := range []string{"../clip.mov", "Media/" + id + "/missing.jpg", "Media/" + id + "/../clip.mov"} {
		write(rel)
		if _, err := Read(root); err == nil {
			t.Fatal(rel)
		}
	}
}

func TestEditsKeepOriginal(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Media", "a")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "山.jpg")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	batch := Selection{Root: root, Photos: []string{path}}
	files, err := batch.EditingCopies()
	if err != nil || len(files) != 1 || files[0] != filepath.Join(root, "Edits", "a", "山.jpg") {
		t.Fatal(files, err)
	}
	if err := os.WriteFile(files[0], []byte("edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = batch.EditingCopies(); err != nil {
		t.Fatal(err)
	}
	for p, expected := range map[string]string{path: "original", files[0]: "edit"} {
		data, err := os.ReadFile(p)
		if err != nil || string(data) != expected {
			t.Fatal(p, err)
		}
	}
}

func TestSources(t *testing.T) {
	const cut = "00000000-0000-4000-8000-000000000001"
	const photoID = "00000000-0000-4000-8000-000000000002"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/assets/" + cut + "/metadata/unimich.editor":
			json.NewEncoder(w).Encode(map[string]any{"value": map[string]any{"selectionAssetIds": []string{photoID, photoID, "../other", cut}}})
		case "/api/assets/" + photoID:
			json.NewEncoder(w).Encode(map[string]string{"id": photoID, "originalFileName": "snow.jpg", "type": "IMAGE"})
		default:
			t.Error("unsafe lookup")
		}
	}))
	defer upstream.Close()
	client := Client{upstream.URL, "fixture"}
	result, err := client.Sources(t.Context(), cut)
	if err != nil || len(result.Items) != 1 || result.Items[0].ID != photoID || !result.Items[0].Supported {
		t.Fatal(result, err)
	}
}
