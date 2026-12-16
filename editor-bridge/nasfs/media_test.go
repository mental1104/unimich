package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

func TestReadAfterMove(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000123"
	dir := t.TempDir()
	before, after := filepath.Join(dir, "before.mov"), filepath.Join(dir, "after.mov")
	if err := os.WriteFile(before, []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "fixture" {
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/api/assets/" + id:
			fmt.Fprintf(w, `{"id":%q,"originalFileName":"sample.MOV"}`, id)
		case "/api/assets/" + id + "/original":
			if r.Header.Get("Range") == "" {
				t.Error("full request")
				w.WriteHeader(400)
				return
			}
			path := before
			if _, err := os.Stat(before); os.IsNotExist(err) {
				path = after
			}
			http.ServeFile(w, r, path)
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	r := &root{client: srv.Client(), origin: srv.URL, key: "fixture"}
	fs.NewNodeFS(r, &fs.Options{})
	ctx := context.Background()
	if _, err := r.Lookup(ctx, "../"+id+".mov", &fuse.EntryOut{}); err != syscall.ENOENT {
		t.Fatal("traversal")
	}
	node, err := r.Lookup(ctx, id+".mov", &fuse.EntryOut{})
	if err != 0 {
		t.Fatal(err)
	}
	f := node.Operations().(*media)
	if _, _, err := f.Open(ctx, syscall.O_WRONLY); err != syscall.EROFS {
		t.Fatal("write permitted")
	}
	if _, _, err := f.Open(ctx, syscall.O_RDONLY); err != 0 {
		t.Fatal(err)
	}
	read := func(offset int64, want string) {
		t.Helper()
		got, err := f.Read(ctx, nil, make([]byte, 4), offset)
		if err != 0 {
			t.Fatal(err)
		}
		data, status := got.Bytes(nil)
		if status != 0 || string(data) != want {
			t.Fatal(status, string(data))
		}
	}
	read(0, "0123")
	if e := os.Rename(before, after); e != nil {
		t.Fatal(e)
	}
	read(4, "4567")
	read(8, "89")
	read(10, "")
	r.key = "revoked"
	if _, err := f.Read(ctx, nil, make([]byte, 4), 0); err == 0 {
		t.Fatal("revoked key")
	}
}
