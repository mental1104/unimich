package httpapi

import (
	"encoding/json"
	"testing"
)

func TestDirectoryAlbumCompatibility(t *testing.T) {
	for _, prefix := range []string{"/**/snipaste/", "%/snipaste/"} {
		raw := map[string]json.RawMessage{"filter": json.RawMessage(`{"originalPath":{"startsWith":"` + prefix + `","notLike":"` + prefix + `%/%"},"visibility":{"eq":"timeline"}}`)}
		check := func(want string) {
			t.Helper()
			q, err := parseStructuredSearch(raw)
			if err != nil {
				t.Fatal(err)
			}
			seen := 0
			for _, c := range q.Filter.Conditions {
				if c.Field == "originalPath" {
					seen++
					expected := want
					if c.Operator == "notLike" {
						expected += "%/%"
					}
					if c.Value.Text != expected {
						t.Fatalf("got %s, wanted %s", c.Value.Text, expected)
					}
				}
			}
			if seen != 2 {
				t.Fatal(seen)
			}
		}
		check(prefix)
		raw["forkAlbumBrowse"] = json.RawMessage(`{"order":"latest"}`)
		check("%/snipaste/")
	}
}
