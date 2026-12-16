package main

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
	s := source{server.URL, "fixture"}
	dir := t.TempDir()
	root := filepath.Join(dir, "A")
	if err := s.stage(root, []string{id, other}); err != nil {
		t.Fatal(err)
	}
	if err := s.stage(root, []string{id}); err == nil {
		t.Fatal("overwrote existing selection")
	}
	next := filepath.Join(dir, "试片 B")
	if err := os.Rename(root, next); err != nil {
		t.Fatal(err)
	}
	paths, _, err := selection(next)
	if err != nil || len(paths) != 2 || paths[0] != filepath.Join(next, "Media", id, name) || paths[0] == paths[1] {
		t.Fatal(paths, err)
	}
	reject := func(ids ...string) {
		t.Helper()
		if err := s.stage(root, ids); err == nil {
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
	if p, _, err := selection(root); err != nil || len(p) != 0 {
		t.Fatal(p, err)
	}
	for _, rel := range []string{"../clip.mov", "Media/" + id + "/missing.jpg", "Media/" + id + "/../clip.mov"} {
		write(rel)
		if _, _, err := selection(root); err == nil {
			t.Fatal(rel)
		}
	}
}

func TestInstall(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Unimich.lua")
	if literal("a\"\n") != `"\097\034\010"` {
		t.Fatal("unsafe Lua literal")
	}
	for _, root := range []string{"A", "B"} {
		if err := install(dir, root, []string{"test"}); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), "local root = "+literal(root)) {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, []byte("user script"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := install(dir, "C", nil); err == nil {
		t.Fatal("overwrote user script")
	}
}
