package oidc

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// TestPictureTrustAndNoCredentials 真实HTTPS分别证明未知CA拒绝及额外CA成功，URL凭据被拒绝且不发出Authorization。
func TestPictureTrustAndNoCredentials(t *testing.T) {
	requests := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("Authorization") != "" {
			t.Error("picture request included credentials")
		}
		_, _ = w.Write([]byte("synthetic-picture"))
	}))
	defer server.Close()
	if _, err := New("").Picture(context.Background(), server.URL); err == nil {
		t.Fatal("untrusted picture CA accepted")
	}
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	provider := New(ca)
	data, err := provider.Picture(context.Background(), server.URL)
	if err != nil || string(data) != "synthetic-picture" {
		t.Fatal("trusted picture fetch failed")
	}
	before := requests
	if _, err = provider.Picture(context.Background(), "https://user:password@"+server.Listener.Addr().String()); err == nil {
		t.Fatal("URL credentials accepted")
	}
	if requests != before {
		t.Fatal("credential URL reached server")
	}
}

// TestPictureDataAndCancellation 验证不经网络的data字节语义、加号和base64空白，以及取消上下文优先拒绝。
func TestPictureDataAndCancellation(t *testing.T) {
	for _, sample := range []struct {
		url, want string
		valid     bool
	}{
		{"data:text/plain,a+b%20c", "a+b c", true}, {"data:;base64,YQ==", "a", true}, {"data:;base64,YQ", "a", true}, {"data:;base64,Y%20Q%3D%3D", "a", true}, {"data:text/plain,hello#ignored", "hello", true}, {"data:missing-comma", "", false}, {"data:;base64,invalid*", "", false},
	} {
		data, err := New("").Picture(context.Background(), sample.url)
		if (err == nil) != sample.valid || sample.valid && string(data) != sample.want {
			t.Fatal("picture data semantics differ")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New("").Picture(ctx, "data:,test"); err != context.Canceled {
		t.Fatal("cancelled picture read accepted")
	}
}
