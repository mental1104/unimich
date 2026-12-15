package httpapi

import "testing"

func TestPortraitFilter(t *testing.T) {
	q, err := parseSearchBranch([]byte(`{"forkPlacement":{"in":["bottomCenter","center"]},"forkShot":{"in":["waist"]},"focalLength":{"gte":70}}`), true)
	if err != nil || len(q.Conditions) != 3 {
		t.Fatal(err)
	}
	for _, v := range []string{`{"forkShot":{"in":["bad"]}}`, `{"forkPlacement":{"in":[]}}`, `{"forkShot":{"eq":"waist"}}`} {
		if _, err := parseSearchBranch([]byte(v), true); err == nil {
			t.Fatal(v)
		}
	}
}
