package searchunicode

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// TestNativeUnicodeFrozenReference 通过真实原生工件核对冻结 Node 的中文分词、Unicode 规范化和全部区域别名。
// 无工件路径时明确跳过；不能把普通 Go check 的跳过计为 ICU 工件验证。
func TestNativeUnicodeFrozenReference(t *testing.T) {
	path := os.Getenv("UNIMICH_TEST_SEARCH_UNICODE")
	if path == "" {
		t.Skip("native Unicode artifact not configured")
	}
	raw, e := os.ReadFile("testdata/node-icu-reference.json")
	if e != nil {
		t.Fatal(e)
	}
	var reference struct {
		ICU     string `json:"icu"`
		Vectors []struct {
			Input, Query string
			Terms        []string
		}
		Countries    [][]string
		LowerVectors []struct{ Input, Lower string }
	}
	if e = json.Unmarshal(raw, &reference); e != nil {
		t.Fatal(e)
	}
	if reference.ICU != "78.3" || len(reference.Vectors) != 30 || len(reference.Countries) != 280 {
		t.Fatal("incomplete original Unicode corpus")
	}
	native := New(path)
	for index, row := range reference.Vectors {
		actual, e := native.HybridQuery(context.Background(), row.Input)
		if e != nil {
			t.Fatalf("case %d: %v", index, e)
		}
		if actual.Query != row.Query || !reflect.DeepEqual(actual.Terms, row.Terms) {
			t.Fatalf("case %d: query %q terms %q; want %q %q", index, actual.Query, actual.Terms, row.Query, row.Terms)
		}
	}
	if len(reference.LowerVectors) != 37 {
		t.Fatal("incomplete lowercase reference")
	}
	names, wantLower := []string{}, []string{}
	for _, row := range reference.LowerVectors {
		names = append(names, row.Input)
		wantLower = append(wantLower, row.Lower)
	}
	lower, e := native.Lower(context.Background(), names)
	if e != nil || !reflect.DeepEqual(lower, wantLower) {
		t.Fatalf("default Unicode lowercase mismatch: %v", e)
	}
	if _, e = native.Lower(context.Background(), []string{"bad\x00frame"}); e == nil {
		t.Fatal("ambiguous database name frame accepted")
	}
	expected := map[string][]string{}
	for _, row := range reference.Countries {
		for _, name := range row {
			expected[name] = append([]string{}, row...)
		}
	}
	for name, want := range expected {
		actual, e := native.CountryNames(context.Background(), name)
		if e != nil || !reflect.DeepEqual(actual, want) {
			t.Fatalf("country %q: %q want %q error %v", name, actual, want, e)
		}
	}
	if !reflect.DeepEqual(native.countries, expected) {
		t.Fatal("country alias map differs from original")
	}
	if values, e := native.CountryNames(context.Background(), "unimich1970-unknown"); e != nil || len(values) != 0 {
		t.Fatal("ordinary word became a country alias")
	}
	values, e := native.CountryNames(context.Background(), "中国")
	if e != nil || len(values) != 2 {
		t.Fatal("known country missing")
	}
	values[0] = "changed"
	again, _ := native.CountryNames(context.Background(), "中国")
	if again[0] == "changed" {
		t.Fatal("caller modified country cache")
	}
	t.Logf("Compared %d original query plans and %d original country pairs using the actual ICU artifact", len(reference.Vectors), len(reference.Countries))
}

// TestNativeUnicodeFailure 不用其他算法掩盖缺失工具，ctx 取消也不能产生部分成功结果。
func TestNativeUnicodeFailure(t *testing.T) {
	native := New("/unimich-fixture1970-missing-tool")
	if _, e := native.HybridQuery(context.Background(), "雪"); e == nil {
		t.Fatal("missing helper silently accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := native.HybridQuery(ctx, "snow"); e != context.Canceled {
		t.Fatalf("cancel error %v", e)
	}
}
