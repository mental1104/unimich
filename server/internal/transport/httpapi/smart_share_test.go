package httpapi

import "testing"

func TestSmartShareFilter(t *testing.T) {
	q, e := SmartShareFilter([]byte(`{"geo":[30,118,500],"takenAfter":"2026-10-07T08:00:00+08:00","takenBefore":"2026-10-07T08:01:30+08:00"}`))
	if e != nil || len(q.Filter.Conditions) != 4 {
		t.Fatal(q, e)
	}
	for _, c := range q.Filter.Conditions {
		if c.Field == "takenAt" && c.Operator == "lte" && c.Value.Date.UTC().Format("15:04:05.000") != "00:01:30.999" {
			t.Fatal(c)
		}
	}
	for _, raw := range []string{`{}`, `{"isArchive":true}`, `{"albumStatus":"notIn"}`, `{"query":{"value":"city","type":"smart"},"city":"x"}`, `{"geo":[30,118,0]}`} {
		if _, e := SmartShareFilter([]byte(raw)); e == nil {
			t.Fatal(raw)
		}
	}
	q, e = SmartShareFilter([]byte(`{"directory":{"path":"/**/test","recursive":false},"fileName":{"operator":"startsWith","values":["a_","b"]},"mediaType":"image"}`))
	if e != nil || len(q.Or) != 2 || len(q.Filter.Conditions) != 4 {
		t.Fatal(q, e)
	}
}

func TestPresetGroups(t *testing.T) {
	const groups = `[{"geo":[30,118,500],"takenBefore":"2026-01-01"},{"directory":{"path":"/test","recursive":false},"fileName":{"operator":"startsWith","values":["a","b"]}}]`
	q, e := SmartShareFilter([]byte(`{"anyOf":` + groups + `,"isFavorite":true}`))
	if e != nil || len(q.Filter.Conditions) != 3 {
		t.Fatal(q, e)
	}
	b, e := parseSearchBranch([]byte(`{"forkGroups":{"any":`+groups+`}}`), true)
	if e != nil || len(b.Conditions) != 1 {
		t.Fatal(e)
	}
	g := b.Conditions[0].Value.Groups
	if len(g) != 2 || len(g[0].Conditions) != 2 || len(g[1].Conditions) != 3 || len(g[1].Conditions[0].Value.Groups) != 2 {
		t.Fatal(g)
	}
	for _, bad := range []string{`[]`, `[{}]`, `[{"query":{"type":"smart","value":"test"}}]`, `[{"anyOf":[{"city":"a"}]}]`, `[{"isArchive":true}]`, `[{"geo":[1,2,0]}]`, `[{"takenAfter":"2026-01-02","takenBefore":"2026-01-01"}]`, `[{"directory":{"path":"/a/../b","recursive":true}}]`} {
		if _, e := SmartShareFilter([]byte(`{"isFavorite":true,"anyOf":` + bad + `}`)); e == nil {
			t.Fatal(bad)
		}
	}
}
