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
