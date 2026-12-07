package futoconnections

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TestPackSizeHTTPInheritanceAndStrictTopology 用实际HTTP发现文档核验三层继承、未指定默认及原未知代码错误。
func TestPackSizeHTTPInheritanceAndStrictTopology(t *testing.T) {
	document := testTopology("cores")
	document["config"].(map[string]any)["restic_pack_size_mib"] = 4
	site := document["sites"].([]any)[0].(map[string]any)
	site["site_config"].(map[string]any)["restic_pack_size_mib"] = 8
	site["clusters"].([]any)[0].(map[string]any)["cluster_config"].(map[string]any)["restic_pack_size_mib"] = 16
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pointer" {
			_ = json.NewEncoder(w).Encode(map[string]string{"meta_url": server.URL + "/meta"})
			return
		}
		_ = json.NewEncoder(w).Encode(document)
	}))
	defer server.Close()
	resolver := New(server.URL + "/pointer")
	for _, test := range []struct {
		placement domain.FutoPlacement
		want      int
		failure   string
	}{
		{domain.FutoPlacement{}, 4, ""},
		{domain.FutoPlacement{SiteCode: textPointer("site")}, 8, ""},
		{domain.FutoPlacement{SiteCode: textPointer("site"), StorageClusterCode: textPointer("cluster")}, 16, ""},
		{domain.FutoPlacement{StorageClusterCode: textPointer("cluster")}, 0, "Cluster 'cluster' was provided without a site"},
		{domain.FutoPlacement{SiteCode: textPointer("absent")}, 0, "Unknown site 'absent'"},
		{domain.FutoPlacement{SiteCode: textPointer("site"), StorageClusterCode: textPointer("absent")}, 0, "Unknown cluster 'absent' for site 'site'"},
	} {
		value, err := resolver.PackSize(context.Background(), test.placement)
		if test.failure != "" {
			if err == nil || err.Error() != test.failure {
				t.Fatalf("unexpected topology error: %v", err)
			}
		} else if err != nil || value == nil || *value != test.want {
			t.Fatal("pack inheritance differs from original")
		}
	}
	// 返回值不允许调用者改写共享缓存，否则并发命令会相互污染pack选项。
	value, _ := resolver.PackSize(context.Background(), domain.FutoPlacement{})
	*value = 99
	again, _ := resolver.PackSize(context.Background(), domain.FutoPlacement{})
	if *again != 4 {
		t.Fatal("caller mutated cached topology")
	}
}

// TestPackSizeAbsentAndUnavailable 保留原发现失败/未提供字段时不传pack标志的语义，不虚构默认大小。
func TestPackSizeAbsentAndUnavailable(t *testing.T) {
	for _, failure := range []bool{false, true} {
		var server *httptest.Server
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if failure {
				w.WriteHeader(503)
				return
			}
			if r.URL.Path == "/pointer" {
				_ = json.NewEncoder(w).Encode(map[string]string{"meta_url": server.URL + "/meta"})
				return
			}
			_ = json.NewEncoder(w).Encode(testTopology("cores"))
		}))
		resolver := New(server.URL + "/pointer")
		value, err := resolver.PackSize(context.Background(), domain.FutoPlacement{})
		server.Close()
		if value != nil || err != nil {
			t.Fatal("missing pack configuration did not preserve tool default")
		}
	}
}
