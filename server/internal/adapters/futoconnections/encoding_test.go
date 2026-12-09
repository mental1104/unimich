package futoconnections

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestOriginalDiscoveryEncoding 重放冻结原版实际响应字节，校验发现客户端解码、损坏拒绝及HTTP协商头。
// 原pointer包含已关闭的原端口，因此这里只验收fetch解码和JSON有效性；主API两跳另由隔离专项证明。
func TestOriginalDiscoveryEncoding(t *testing.T) {
	data, err := os.ReadFile("testdata-encoding-reference.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		NodeVersion string `json:"nodeVersion"`
		Cases       []struct {
			Stage    string `json:"stage"`
			Mode     string `json:"mode"`
			Accepted bool   `json:"accepted"`
			Requests []struct {
				AcceptEncoding string `json:"acceptEncoding"`
			} `json:"requests"`
			Wire struct {
				Encoding string `json:"encoding"`
				Bytes    string `json:"bytes"`
				JSON     string `json:"json"`
			} `json:"wire"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &reference); err != nil {
		t.Fatal(err)
	}
	if reference.NodeVersion != "v24.22.1" || len(reference.Cases) != 52 {
		t.Fatal("unexpected frozen encoding reference")
	}
	for _, test := range reference.Cases {
		t.Run(test.Stage+"/"+test.Mode, func(t *testing.T) {
			wire, err := base64.StdEncoding.DecodeString(test.Wire.Bytes)
			if err != nil {
				t.Fatal(err)
			}
			header := make(chan string, 1)
			// 协议替身发送原始压缩字节，禁止按本实现重新压缩或替换失败语料。
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				header <- r.Header.Get("Accept-Encoding")
				if test.Wire.Encoding != "" {
					w.Header().Set("Content-Encoding", test.Wire.Encoding)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(wire)
			}))
			defer server.Close()
			resolver := New(server.URL)
			defer resolver.Close()
			decoded, err := resolver.fetch(context.Background(), server.URL)
			accepted := err == nil && json.Valid(decoded)
			if accepted != test.Accepted {
				t.Errorf("accepted=%v want=%v error=%v", accepted, test.Accepted, err)
			}
			if accepted {
				// 只归一化原进程的随机loopback端口，其他已解压JSON字节必须逐字相同。
				text := regexp.MustCompile(`http://127\.0\.0\.1:[0-9]+/metadata`).ReplaceAllString(string(decoded), "http://127.0.0.1:<port>/metadata")
				if strings.TrimSpace(text) != test.Wire.JSON {
					t.Fatal("decoded original JSON bytes differ")
				}
			}
			if got := <-header; got != test.Requests[0].AcceptEncoding {
				t.Errorf("accept-encoding=%q want=%q", got, test.Requests[0].AcceptEncoding)
			}
		})
	}
}
