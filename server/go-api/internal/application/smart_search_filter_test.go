package application

import (
	"encoding/base64"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"strings"
	"testing"
)

// TestSmartExifConversion 核对实际数字提取才切换形状，同操作后值覆盖、其他操作保留，零分母不被吃掉。
func TestSmartExifConversion(t *testing.T) {
	text := "旅行 ISO>=100 ISO<800 ISO>=200 光圈=2.8 焦距>=35mm 快门<1/50秒"
	q := domain.SmartSearchRequest{Query: &text, Legacy: domain.MetadataSearch{Size: 100, Page: 1, Terms: []domain.SearchTerm{{Field: "isFavorite", Flag: false}, {Field: "isMotion", Flag: true}}}}
	converted := applySmartExif(q)
	if !converted.IsStructured || converted.Query == nil || *converted.Query != "旅行" || converted.Structured.Page != nil {
		t.Fatal("numeric query shape/page mismatch")
	}
	numbers := map[string]float64{}
	for _, condition := range converted.Structured.Filter.Conditions {
		numbers[string(condition.Field)+"/"+string(condition.Operator)] = condition.Value.Number
	}
	for key, value := range map[string]float64{"iso/gte": 200, "iso/lt": 800, "fNumber/eq": 2.8, "focalLength/gte": 35, "exposureTime/lt": 0.02} {
		if numbers[key] != value {
			t.Fatalf("%s: %v", key, numbers[key])
		}
	}
	if !smartHasField(converted.Structured.Filter, "isFavorite") || smartHasField(converted.Structured.Filter, "isMotion") {
		t.Fatal("original limited legacy conversion changed")
	}
	if q.Query == nil || *q.Query != text || q.IsStructured {
		t.Fatal("caller query mutated")
	}
	bad := "快门>1/0 snow"
	q.Query = &bad
	if result := applySmartExif(q); result.IsStructured || result.Query == nil || *result.Query != bad {
		t.Fatal("zero denominator removed or changed shape")
	}
}

// TestSmartExifStructuredMerge 验证已提供筛选保留原等值、另一比较与显式页码，不被新增数值条件擦掉。
func TestSmartExifStructuredMerge(t *testing.T) {
	text := "ISO>=100"
	page := int64(5)
	q := domain.SmartSearchRequest{Query: &text, IsStructured: true, Structured: domain.StructuredSearch{Size: 10, Page: &page, Filter: domain.SearchBranch{Conditions: []domain.SearchCondition{{Field: "iso", Operator: "eq", Value: domain.SearchValue{Kind: domain.SearchNumber, Number: 400}}}}}}
	out := applySmartExif(q)
	if out.Query != nil || len(out.Structured.Filter.Conditions) != 2 || len(q.Structured.Filter.Conditions) != 1 || out.Structured.Page == nil || *out.Structured.Page != 5 {
		t.Fatal("structured numeric merge changed original filters")
	}
	out.Structured.Filter.Conditions[0].Value.Number = 800
	if q.Structured.Filter.Conditions[0].Value.Number != 400 {
		t.Fatal("structured input borrowed mutable conditions")
	}
}

// TestSmartContinuationScope 核对原三字段严格游标、正安全整数、上下文绑定与 Node 宽容 Base64 字母表。
func TestSmartContinuationScope(t *testing.T) {
	fingerprint := strings.Repeat("a", 64)
	if n, e := decodeSmartContinuation(nil, fingerprint); e != nil || n != 0 {
		t.Fatal("first page cursor rejected")
	}
	makeCursor := func(raw string) string { return base64.RawURLEncoding.EncodeToString([]byte(raw)) }
	valid := makeCursor(`{"version":1,"offset":60,"fingerprint":"` + fingerprint + `"}`)
	for _, value := range []string{valid, valid + "===", " \n" + valid[:5] + "!" + valid[5:]} {
		if n, e := decodeSmartContinuation(&value, fingerprint); e != nil || n != 60 {
			t.Fatalf("valid cursor %d %v", n, e)
		}
	}
	for _, raw := range []string{`null`, `{"version":2,"offset":60,"fingerprint":"` + fingerprint + `"}`, `{"version":1,"offset":0,"fingerprint":"` + fingerprint + `"}`, `{"version":1,"offset":1.5,"fingerprint":"` + fingerprint + `"}`, `{"version":1,"offset":9007199254740992,"fingerprint":"` + fingerprint + `"}`, `{"version":1,"offset":60,"fingerprint":"` + fingerprint + `","extra":true}`} {
		value := makeCursor(raw)
		if _, e := decodeSmartContinuation(&value, fingerprint); e == nil {
			t.Fatalf("invalid continuation accepted: %s", raw)
		}
	}
	if _, e := decodeSmartContinuation(&valid, strings.Repeat("b", 64)); e == nil {
		t.Fatal("changed context accepted")
	}
}

// TestSmartExifUnicodeSpaces 保留原 JS 数值表达式的 NBSP/全角空格，不把它们误留给向量编码器。
func TestSmartExifUnicodeSpaces(t *testing.T) {
	text := "ISO\u00a0≥\u3000100"
	result := applySmartExif(domain.SmartSearchRequest{Query: &text, Legacy: domain.MetadataSearch{Size: 100, Page: 1}})
	if result.Query != nil || !result.IsStructured {
		t.Fatal("Unicode spaces in numeric query not consumed")
	}
	found := false
	for _, condition := range result.Structured.Filter.Conditions {
		found = found || condition.Field == "iso" && condition.Operator == "gte" && condition.Value.Number == 100
	}
	if !found {
		t.Fatal("ISO range missing")
	}
}
