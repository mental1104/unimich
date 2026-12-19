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

func TestVersionCountPreset(t *testing.T) {
	for _, n := range []string{"0", "1", "5", "-1", "1.5", "null", "2147483648", `"4"`} {
		valid := n == "0" || n == "1" || n == "5"
		_, err := parseSearchBranch(json.RawMessage(`{"forkVersionCount":{"gt":`+n+`}}`), true)
		if (err == nil) != valid {
			t.Fatalf("filter %s: %v", n, err)
		}
		for _, shared := range []bool{true, false} {
			q, err := compilePresetFilter(json.RawMessage(`{"versionCount":`+n+`}`), shared)
			if (err == nil) != valid {
				t.Fatalf("preset %s: %v", n, err)
			}
			if valid && (q.Filter.Conditions[0].Field != "forkVersionCount" || q.Filter.Conditions[0].Operator != "gt") {
				t.Fatal(q.Filter)
			}
		}
	}
}
