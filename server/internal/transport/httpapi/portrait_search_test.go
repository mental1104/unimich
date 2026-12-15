package httpapi

import "testing"

func TestPortraitFilter(t *testing.T) {
	q, err := parseSearchBranch([]byte(`{"forkPlacement":{"in":["bottomCenter","center","grid8","farLeft","gold1","cross3","heat99"]},"forkShot":{"in":["waist"]},"focalLength":{"gte":70}}`), true)
	if err != nil || len(q.Conditions) != 3 {
		t.Fatal(err)
	}
	for _, v := range []string{`{"forkPlacement":{"in":["heat100"]}}`, `{"forkPlacement":{"in":["grid9"]}}`, `{"forkShot":{"in":["bad"]}}`, `{"forkPlacement":{"in":[]}}`, `{"forkShot":{"eq":"waist"}}`} {
		if _, err := parseSearchBranch([]byte(v), true); err == nil {
			t.Fatal(v)
		}
	}
}
