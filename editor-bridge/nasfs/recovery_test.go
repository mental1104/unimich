package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestRecoveryCredential(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/api-keys/me" {
			t.Error("unexpected endpoint")
		}
		switch r.Header.Get("x-api-key") {
		case "read-only":
			w.Write([]byte(`{"permissions":["asset.read","asset.download","asset.view","album.read"]}`))
		case "unsafe":
			w.Write([]byte(`{"permissions":["asset.read","asset.download","asset.upload"]}`))
		default:
			w.WriteHeader(401)
		}
	}))
	defer srv.Close()
	if err := provision(dir, srv.URL, "read-only", srv.Client()); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"unsafe", "revoked"} {
		if provision(dir, srv.URL, key, srv.Client()) == nil {
			t.Fatal("accepted invalid key")
		}
	}
	if key, err := savedKey(dir, srv.URL); err != nil || key != "read-only" {
		t.Fatal("failed to preserve authorization")
	}
	if _, err := savedKey(dir, "https://other.invalid"); err == nil {
		t.Fatal("origin mismatch")
	}
	path := filepath.Join(dir, "credential")
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := savedKey(dir, srv.URL); err == nil {
		t.Fatal("unsafe mode")
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".old", path); err != nil {
		t.Fatal(err)
	}
	if provision(dir, srv.URL, "read-only", srv.Client()) == nil {
		t.Fatal("symlink destination")
	}
}
