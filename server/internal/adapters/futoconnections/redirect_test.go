package futoconnections

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// TestOriginalDiscoveryRedirectLimit 用冻结原版实际HTTP参照验证两次独立fetch各允许20次跳转；不使用生产网络。
func TestOriginalDiscoveryRedirectLimit(t *testing.T) {
	data, err := os.ReadFile("testdata-redirect-reference.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		NodeVersion string `json:"nodeVersion"`
		Cases       []struct {
			Status    int      `json:"status"`
			Stage     string   `json:"stage"`
			Redirects int      `json:"redirects"`
			Accepted  bool     `json:"accepted"`
			Paths     []string `json:"paths"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &reference); err != nil {
		t.Fatal(err)
	}
	if reference.NodeVersion != "v24.22.1" || len(reference.Cases) != 70 {
		t.Fatal("unexpected original reference identity or coverage")
	}
	for _, test := range reference.Cases {
		t.Run(fmt.Sprintf("%d/%s/%d", test.Status, test.Stage, test.Redirects), func(t *testing.T) {
			paths := []string{}
			var server *httptest.Server
			// 本地协议替身只发送相对Location和公开拓扑，记录实际到达的各跳路径。
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
				step, _ := strconv.Atoi(parts[1])
				if parts[0] == test.Stage && step < test.Redirects {
					w.Header().Set("Location", fmt.Sprintf("/%s/%d", parts[0], step+1))
					w.WriteHeader(test.Status)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if parts[0] == "pointer" {
					_ = json.NewEncoder(w).Encode(map[string]string{"meta_url": server.URL + "/metadata/0"})
					return
				}
				_ = json.NewEncoder(w).Encode(testTopology("4"))
			}))
			defer server.Close()
			resolver := New(server.URL + "/pointer/0")
			defer resolver.Close()
			base, err := resolver.BaseURL(context.Background())
			accepted := err == nil && base == "https://cloud.example.invalid"
			if accepted != test.Accepted || !reflect.DeepEqual(paths, test.Paths) {
				t.Fatalf("accepted=%v want=%v requests=%d want=%d error=%v", accepted, test.Accepted, len(paths), len(test.Paths), err)
			}
		})
	}
}
