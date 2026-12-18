package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestReadOnlyMCP(t *testing.T) {
	const id = "11111111-2222-3333-4444-555555555555"
	const token = "00000000000000000000000000000000"
	key := t.TempDir() + "/key"
	if err := os.WriteFile(key, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p map[string]any
		if json.NewDecoder(r.Body).Decode(&p) != nil || p["visibility"] != "timeline" || r.Method != "POST" || r.Header.Get("x-api-key") != token {
			t.Error("bad upstream request")
		}
		switch r.URL.Path {
		case "/api/search/statistics":
			if p["type"] != "VIDEO" {
				t.Error(p)
			}
			io.WriteString(w, `{"total":42,"secret":"PRIVATE"}`)
			return
		case "/api/search/smart":
			if p["query"] != "sky" || p["page"] != float64(2) || p["type"] != "IMAGE" {
				t.Error(p)
			}
		case "/api/search/metadata":
			if p["id"] != nil && p["id"] != id {
				t.Error(p)
			}
			if p["model"] == "error" {
				http.Error(w, "PRIVATE", 500)
				return
			}
		default:
			t.Error("unexpected endpoint")
		}
		row := map[string]any{"id": id, "type": "IMAGE", "fileCreatedAt": "2020-01-01T00:00:00Z", "visibility": "timeline", "isArchived": false, "isTrashed": false, "originalFileName": "PRIVATE\\file.NEF", "duration": 1234, "originalPath": "PRIVATE", "exifInfo": map[string]any{"longitude": 45, "fileSizeInByte": 5432, "model": "Camera"}, "people": []string{"PRIVATE"}}
		items := []any{row}
		if p["id"] == nil {
			for _, v := range []string{"hidden", "locked", "archive", "timeline"} {
				items = append(items, map[string]any{"id": id, "type": "IMAGE", "fileCreatedAt": row["fileCreatedAt"], "visibility": v, "isArchived": false, "isTrashed": v == "timeline"})
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"assets": map[string]any{"items": items, "nextPage": "3"}})
	}))
	defer backend.Close()
	h := library{backend.URL, key, backend.Client()}.handler(token)
	call := func(method, params, auth string, status int) string {
		t.Helper()
		req := httptest.NewRequest("POST", "http://127.0.0.1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`))
		req.Header.Set("X-Unimich-MCP", auth)
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		b := w.Body.String()
		if w.Code != status || strings.Contains(b, "PRIVATE") || strings.Contains(b, "longitude") {
			t.Fatal(w.Code, b)
		}
		return b
	}
	call("tools/list", "{}", "", 401)
	if b := call("tools/list", "{}", token, 200); strings.Count(b, `"readOnlyHint":true`) != 6 {
		t.Fatal(b)
	}
	for _, tc := range []struct{ name, args, want string }{
		{"search_assets", "{}", id},
		{"get_asset_metadata", `{"id":"` + id + `"}`, `"fileSizeBytes":5432`},
		{"semantic_search", `{"query":"sky","page":2,"type":"IMAGE"}`, `"nextPage":3`},
		{"get_library_stats", `{"type":"VIDEO"}`, `"total":42`},
		{"search_assets", `{"visibility":"locked"}`, `"isError":true`},
		{"search_assets", `{"model":"error"}`, `"isError":true`},
		{"search_assets", `{"page":101}`, `"isError":true`},
	} {
		b := call("tools/call", `{"name":"`+tc.name+`","arguments":`+tc.args+`}`, token, 200)
		if tc.name == "get_asset_metadata" && (!strings.Contains(b, `"originalFileName":"file.NEF"`) || !strings.Contains(b, `"extension":"nef"`) || !strings.Contains(b, `"durationMs":1234`)) {
			t.Fatal(b)
		}
		if tc.name == "search_assets" && strings.Contains(b, "file.NEF") {
			t.Fatal(b)
		}
		if !strings.Contains(b, tc.want) || strings.Count(b, id) > 2 {
			t.Fatal(tc.name, b)
		}
	}
	if b := call("tools/list", "{}", token, 200); b == "" {
		t.Fatal(b)
	}
}

func TestTunnelDiscovery(t *testing.T) {
	h := library{}.handler(strings.Repeat("x", 32))
	for path, want := range map[string]int{"/.well-known/oauth-protected-resource": 404, "/.well-known/oauth-authorization-server": 404, "/mcp": 401} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Fatal(path, w.Code)
		}
	}
}

func TestAggregateTools(t *testing.T) {
	const token = "00000000000000000000000000000000"
	key := t.TempDir() + "/key"
	if err := os.WriteFile(key, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q aggregation
		if r.URL.Path != "/api/fork/search/aggregate" || r.Method != "POST" || json.NewDecoder(r.Body).Decode(&q) != nil || len(q.GroupBy) == 0 {
			t.Error("bad route")
			return
		}
		if q.GroupBy[0] == "year" {
			if q.Timezone != "Asia/Shanghai" || q.After == "" || len(q.GroupBy) != 3 || len(q.Metrics) != 3 {
				t.Error(q)
			}
			io.WriteString(w, `{"columns":["year","model","type","count","totalSize","distinctDays"],"rows":[[2022,null,"IMAGE",1,1024,1]],"timezone":"Asia/Shanghai","scope":"visible","deduplication":"original"}`)
		} else {
			if q.GroupBy[0] != "model" || q.Metrics[0] != "count" || q.Scope != "owner" || !q.ExcludeScreenshots {
				t.Error(q)
			}
			io.WriteString(w, `{"columns":["model","count"],"rows":[["Camera",2]],"timezone":"UTC","scope":"owner","deduplication":"original","nextOffset":1}`)
		}
	}))
	defer backend.Close()
	h := library{backend.URL, key, backend.Client()}.handler(token)
	for _, tc := range []struct{ name, args, want string }{
		{"aggregate_assets", `{"takenAfter":"2022-01-01T00:00:00+08:00","groupBy":["year","model","type"],"metrics":["count","totalSize","distinctDays"],"timezone":"Asia/Shanghai"}`, `[2022,null,"IMAGE",1,1024,1]`},
		{"list_metadata_values", `{"field":"model","scope":"owner","excludeScreenshots":true}`, `"nextOffset":1`},
	} {
		req := httptest.NewRequest("POST", "http://127.0.0.1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tc.name+`","arguments":`+tc.args+`}}`))
		req.Header.Set("X-Unimich-MCP", token)
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if !strings.Contains(w.Body.String(), tc.want) {
			t.Fatal(w.Body.String())
		}
	}
}
