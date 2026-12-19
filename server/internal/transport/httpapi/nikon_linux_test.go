package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type nikonIdentity struct {
	ports.IdentityStore
	ports.SharedLinkStore
}

func (*nikonIdentity) SessionByHash(_ context.Context, digest []byte) (domain.Session, error) {
	valid := sha256.Sum256([]byte("signed-in"))
	if !bytes.Equal(valid[:], digest) {
		return domain.Session{}, ports.ErrNotFound
	}
	return domain.Session{UserID: "owner"}, nil
}

func (*nikonIdentity) UserByID(context.Context, string) (domain.User, error) {
	return domain.User{ID: "owner"}, nil
}

func (*nikonIdentity) APIKeyByHash(context.Context, []byte) (domain.APIKey, error) {
	return domain.APIKey{UserID: "owner", Permissions: []string{"all"}}, nil
}

func (*nikonIdentity) SharedIdentity(context.Context, []byte, *string) (domain.SharedLink, domain.User, error) {
	return domain.SharedLink{ID: "shared"}, domain.User{ID: "owner"}, nil
}

// 使用实际静态目录、认证控制器和维护路由。只模拟身份存储，用空 WASM 模块检查字节。
func TestNikonDecoder(t *testing.T) {
	t.Run("decoder", func(t *testing.T) {
		checkNikonFile(t, "he-v1.wasm", "application/wasm", []byte("\x00asm\x01\x00\x00\x00"))
	})
	t.Run("recipes", func(t *testing.T) { checkNikonFile(t, "recipes-v1.json", "application/json", []byte("[1,2,34]")) })
}
func checkNikonFile(t *testing.T, name, content string, module []byte) {
	endpoint := "/api/fork/nikon/" + name
	private := "/.nikon/" + name
	root := t.TempDir()
	for _, name := range []string{private, private + ".gz", "/nikon/" + name, endpoint + ".br", "/.nikon/.well-known/alias.wasm"} {
		filename := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, module, 0600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := storage.NewWebFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	store := &nikonIdentity{}
	s := Server{nikonDecoder: files, identity: application.NewIdentity(store, nil, nil, nil), sharedLinks: application.NewSharedLinks(store)}
	r := chi.NewRouter()
	r.Use(expressRouteDefaults)
	s.nikonRoutes(r)
	web, err := NewWeb(files, nil, false, "production", r)
	if err != nil {
		t.Fatal(err)
	}
	maintenance, err := NewWeb(files, nil, true, "production", NewMaintenance(nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	request := func(handler http.Handler, method, path, session, key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Accept-Encoding", "br, gzip")
		req.Header.Set("Accept", content)
		if session != "" {
			req.AddCookie(&http.Cookie{Name: "immich_access_token", Value: session})
		}
		req.Header.Set("x-api-key", key)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	for _, method := range []string{"GET", "HEAD"} {
		for _, tc := range []struct {
			query, cookie, apiKey string
			status                int
		}{
			{"", "", "", 401},
			{"", "invalid", "", 401},
			{"", "", "admin", 403},
			{"?key=share", "signed-in", "", 403},
			{"?slug=shared", "", "", 403},
			{"", "signed-in", "", 200},
		} {
			w := request(web, method, endpoint+tc.query, tc.cookie, tc.apiKey)
			if w.Code != tc.status {
				t.Fatalf("%s %+v: got status %d", method, tc, w.Code)
			}
			if tc.status == 200 {
				if w.Header().Get("Content-Type") != content || w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("Content-Length") != "8" {
					t.Fatalf("unexpected response headers: %v", w.Header())
				}
				if method == "GET" && !bytes.Equal(module, w.Body.Bytes()) || method == "HEAD" && w.Body.Len() != 0 {
					t.Fatalf("unexpected %s body", method)
				}
			}
		}
		if w := request(maintenance, method, endpoint, "signed-in", ""); w.Code != http.StatusNotFound {
			t.Fatalf("maintenance %s returned %d", method, w.Code)
		}
		for _, path := range []string{private, private + ".gz", "/%2Enikon/" + name, "/.nikon/.well-known/alias.wasm", "/nikon/" + name, endpoint + ".br"} {
			for _, handler := range []http.Handler{web, maintenance} {
				w := request(handler, method, path, "", "")
				if w.Code == http.StatusOK || bytes.Contains(w.Body.Bytes(), module) {
					t.Fatalf("static alias exposed: %s %s", method, path)
				}
			}
		}
	}
	if err := os.Remove(filepath.Join(root, private)); err != nil {
		t.Fatal(err)
	}
	if w := request(web, "GET", endpoint, "signed-in", ""); w.Code != http.StatusNotFound {
		t.Fatalf("absent module returned %d", w.Code)
	}
}
