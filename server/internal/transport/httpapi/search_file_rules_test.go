package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPresetFileRules(t *testing.T) {
	for _, raw := range []string{
		`{"fileName":{"operator":"startsWith","values":["GameA_","GameB_%"]},"directory":{"path":"/library/Steam","recursive":true},"mediaType":"image"}`,
		`{"fileName":{"operator":"endsWith","values":[".png"]}}`,
		`{"fileName":{"operator":"contains","values":["\\_%"]}}`,
		`{"directory":{"path":"/","recursive":false}}`,
		`{"query":{"value":"sample","type":"smart"}}`,
	} {
		t.Run(raw, func(t *testing.T) {
			if _, err := presetConditions(json.RawMessage(raw)); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, raw := range []string{
		`{"fileName":{"operator":"regex","values":[".*"]}}`,
		`{"fileName":{"operator":"startsWith","values":[]}}`,
		`{"fileName":{"operator":"startsWith","values":[""]}}`,
		`{"fileName":{"operator":"startsWith","values":[" "]}}`,
		`{"fileName":{"operator":"startsWith","values":["a\u0000b"]}}`,
		`{"fileName":{"operator":"startsWith","values":[1]}}`,
		`{"fileName":{"operator":"startsWith","values":["abc"],"extra":true}}`,
		`{"fileName":{"operator":"startsWith","values":["` + strings.Repeat("a", 257) + `"]}}`,
		`{"fileName":{"operator":"startsWith","values":[` + strings.Repeat(`"a",`, 20) + `"b"]}}`,
		`{"directory":{"path":"relative/path","recursive":true}}`,
		`{"directory":{"path":"/a/../b","recursive":true}}`,
		`{"directory":{"path":"/a/./b","recursive":true}}`,
		`{"directory":{"path":"/a","recursive":null}}`,
		`{"directory":{"path":"/a","recursive":"true"}}`,
		`{"directory":{"path":"/a"}}`,
		`{"directory":{"path":"/a","recursive":false,"extra":true}}`,
		`{"directory":{"path":"/a\u0000b","recursive":true}}`,
		`{"directory":{"path":"/` + strings.Repeat("a", 4096) + `","recursive":true}}`,
	} {
		if _, err := presetConditions(json.RawMessage(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
