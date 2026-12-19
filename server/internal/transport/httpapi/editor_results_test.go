package httpapi

import (
	"encoding/json"
	"testing"
)

func TestEditorResultPreset(t *testing.T) {
	for category, flag := range map[string]string{"lightroom-result": "forkLightroomResult", "affinity-result": "forkAffinityResult", "versions-over-three": "forkPhotoVersionsOverThree"} {
		for _, shared := range []bool{false, true} {
			query, err := compilePresetFilter(json.RawMessage(`{"mediaType":"image","mediaCategory":"`+category+`"}`), shared)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, c := range query.Filter.Conditions {
				if string(c.Field) == flag && c.Operator == "eq" && c.Value.Flag {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing %s: %+v", flag, query.Filter)
			}
		}
		if _, err := parseSearchBranch(json.RawMessage(`{"`+flag+`":{"eq":"true"}}`), true); err == nil {
			t.Fatal("accepted string flag")
		}
	}
}
