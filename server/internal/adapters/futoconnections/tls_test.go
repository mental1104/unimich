package futoconnections

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDiscoveryExtraCAKeepsCertificateVerification 用真实TLS核验附加CA、无CA/无效文件拒绝及主机名检查。
func TestDiscoveryExtraCAKeepsCertificateVerification(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pointer" {
			_ = json.NewEncoder(w).Encode(map[string]string{"meta_url": server.URL + "/meta"})
			return
		}
		_ = json.NewEncoder(w).Encode(testTopology("2"))
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()
	file := filepath.Join(t.TempDir(), "synthetic-ca.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	trusted := NewWithExtraCA(server.URL+"/pointer", file)
	defer trusted.Close()
	root, err := trusted.BaseURL(context.Background())
	if err != nil || root != "https://cloud.example.invalid" {
		t.Fatal("extra CA did not enable verified discovery")
	}
	if trusted.transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("certificate verification was disabled")
	}
	malformed := filepath.Join(t.TempDir(), "malformed.pem")
	if err := os.WriteFile(malformed, []byte("synthetic-not-a-certificate1970"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, ca := range []string{"", filepath.Join(t.TempDir(), "missing.pem"), malformed} {
		untrusted := NewWithExtraCA(server.URL+"/pointer", ca)
		if _, err := untrusted.BaseURL(context.Background()); err == nil {
			t.Fatal("untrusted certificate accepted")
		}
		untrusted.Close()
	}
	wrongHost := NewWithExtraCA(strings.Replace(server.URL, "127.0.0.1", "localhost", 1)+"/pointer", file)
	defer wrongHost.Close()
	if _, err := wrongHost.BaseURL(context.Background()); err == nil {
		t.Fatal("extra CA bypassed hostname verification")
	}
}
