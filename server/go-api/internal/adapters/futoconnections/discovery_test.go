package futoconnections

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TestOriginalExpressionGrammar 固定原表达式优先级、二元函数及拒绝边界，防止替换成可执行语言。
func TestOriginalExpressionGrammar(t *testing.T) {
	for _, test := range []struct {
		expression string
		value      float64
	}{{"cores", 8}, {"1+2*3", 7}, {"(1+2)*3", 9}, {"cores/3", 8.0 / 3}, {"min(cores*2,max(2,cores/2))", 4}, {"1-4", -3}, {"\ufeff cores\u2029+1", 9}, {"0008", 8}, {"min(" + strings.Repeat("9", 400) + ",1)", 1}} {
		t.Run(test.expression[:min(len(test.expression), 50)], func(t *testing.T) {
			value, e := evaluate(test.expression, 8)
			if e != nil || value != test.value {
				t.Fatalf("value=%v error=%v", value, e)
			}
		})
	}
	for _, expression := range []string{"", "-1", "+1", "1.5", "cores[0]", "process.exit()", "Math.min(1,2)", "min(1)", "min(1,2,3)", "1/0", "0/0", "cores 1", "CORES", "1e3", "1\u0085+2"} {
		if _, e := evaluate(expression, 8); e == nil {
			t.Errorf("unexpected accepted expression %q", expression)
		}
	}
}

// testTopology 生成满足原严格 schema 的公开发现夹具，global 可覆盖全局数学表达式。
func testTopology(global string) map[string]any {
	return map[string]any{"api_root": "https://cloud.example.invalid/api", "config": map[string]any{"connections_math": global}, "default_site": "site", "sites": []any{map[string]any{"code": "site", "display_name": "Site", "description": "", "rest_url": "https://rest.example.invalid", "default_cluster": "cluster", "site_config": map[string]any{"connections_math": "cores/2"}, "clusters": []any{map[string]any{"code": "cluster", "display_name": "Cluster", "cluster_config": map[string]any{"connections_math": "cores*3"}}}}}}
}

// textPointer 为只读夹具提供 nullable 字符串，不向生产配置引入测试开关。
func textPointer(s string) *string { return &s }

// TestDiscoveryInheritanceAndCache 通过实际 HTTP 验证两跳发现、层级覆盖、未知放置回退及失败旧值缓存。
func TestDiscoveryInheritanceAndCache(t *testing.T) {
	now := time.Unix(1000, 0)
	requests := 0
	failed := false
	document := testTopology("min(cores*2,128)")
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if failed {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/pointer" {
			fmt.Fprintf(w, `{"meta_url":%q}`, server.URL+"/meta")
			return
		}
		_ = json.NewEncoder(w).Encode(document)
	}))
	defer server.Close()
	resolver := New(server.URL + "/pointer")
	resolver.cores = func() int { return 8 }
	resolver.now = func() time.Time { return now }
	for _, test := range []struct {
		p     domain.FutoPlacement
		value float64
	}{{domain.FutoPlacement{}, 16}, {domain.FutoPlacement{SiteCode: textPointer("site")}, 4}, {domain.FutoPlacement{SiteCode: textPointer("site"), StorageClusterCode: textPointer("cluster")}, 24}, {domain.FutoPlacement{SiteCode: textPointer("unknown")}, 16}, {domain.FutoPlacement{SiteCode: textPointer("site"), StorageClusterCode: textPointer("unknown")}, 16}, {domain.FutoPlacement{StorageClusterCode: textPointer("cluster")}, 16}} {
		value, source := resolver.Resolve(context.Background(), test.p)
		if value != test.value || source != "well-known" {
			t.Fatalf("value=%v source=%s", value, source)
		}
	}
	if requests != 2 {
		t.Fatalf("cache requests=%d", requests)
	}
	now = now.Add(5 * time.Minute)
	failed = true
	value, source := resolver.Resolve(context.Background(), domain.FutoPlacement{})
	if value != 16 || source != "well-known" || requests != 3 {
		t.Fatal("stale fallback failed")
	}
	now = now.Add(59 * time.Second)
	_, _ = resolver.Resolve(context.Background(), domain.FutoPlacement{})
	if requests != 3 {
		t.Fatal("failure cache was bypassed")
	}
	now = now.Add(time.Second)
	failed = false
	document = testTopology("0-5")
	value, source = resolver.Resolve(context.Background(), domain.FutoPlacement{})
	if value != 1 || source != "well-known" || requests != 5 {
		t.Fatal("cache refresh or lower clamp failed")
	}
	now = now.Add(5 * time.Minute)
	document = testTopology("1/0")
	value, source = resolver.Resolve(context.Background(), domain.FutoPlacement{})
	if value != 8 || source != "cores" {
		t.Fatal("invalid math did not fall back to CPU count")
	}
}

// TestStrictDiscoveryAndFailureRecovery 校验缺失/未知字段、拓扑引用与两跳失败不污染缓存。
func TestStrictDiscoveryAndFailureRecovery(t *testing.T) {
	baseline, _ := json.Marshal(testTopology("cores"))
	for _, modify := range []func(map[string]any){func(v map[string]any) { delete(v, "api_root") }, func(v map[string]any) { v["extra"] = true }, func(v map[string]any) { v["default_site"] = "absent" }, func(v map[string]any) { v["config"] = map[string]any{"connections_math": nil} }, func(v map[string]any) { v["config"] = map[string]any{"restic_pack_size_mib": 129} }, func(v map[string]any) { site := v["sites"].([]any)[0].(map[string]any); delete(site, "description") }, func(v map[string]any) { v["sites"].([]any)[0].(map[string]any)["default_cluster"] = "absent" }} {
		var v map[string]any
		_ = json.Unmarshal(baseline, &v)
		modify(v)
		data, _ := json.Marshal(v)
		if _, e := parseTopology(data); e == nil {
			t.Fatal("invalid topology accepted")
		}
	}
	now := time.Unix(1000, 0)
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests++; w.WriteHeader(503) }))
	defer server.Close()
	resolver := New(server.URL)
	resolver.cores = func() int { return 6 }
	resolver.now = func() time.Time { return now }
	for i := 0; i < 2; i++ {
		value, source := resolver.Resolve(context.Background(), domain.FutoPlacement{})
		if value != 6 || source != "cores" {
			t.Fatal("unavailable discovery did not fall back")
		}
	}
	if requests != 1 {
		t.Fatal("cold failure cache missing")
	}
	now = now.Add(time.Minute)
	_, _ = resolver.Resolve(context.Background(), domain.FutoPlacement{})
	if requests != 2 {
		t.Fatal("cold failure retry missing")
	}
}
