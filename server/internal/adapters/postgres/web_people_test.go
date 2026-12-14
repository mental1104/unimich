package postgres

import (
	"strings"
	"testing"
)

func TestWebPeopleOrder(t *testing.T) {
	ids := []string{"a", "b", "c", "d", "e"}
	for i, want := range []string{"eac", "cbd", "d", ""} {
		if got := strings.Join(orderedPersonPage(ids, "gone,e,a,c,e", int64(i+1), 2), ""); got != want {
			t.Fatalf("page %d: %s", i, got)
		}
	}
}
