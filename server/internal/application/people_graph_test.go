package application

import "testing"

func TestPeopleGraphPreferences(t *testing.T) {
	a, b := "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"
	for _, c := range []struct {
		k, v string
		ok   bool
	}{{"self", a, true}, {"self", "", true}, {"self", "invalid", false}, {a + ":" + b, "confirmed", true}, {b + ":" + a, "confirmed", false}, {a + ":" + b, "rejected", true}, {a + ":" + a, "confirmed", false}, {a + ":" + b, "friend", false}} {
		if validBrowseOption("people-graph", c.k, c.v) != c.ok {
			t.Fatal(c)
		}
	}
}
