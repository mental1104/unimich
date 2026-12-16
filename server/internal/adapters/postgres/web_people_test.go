package postgres

import (
	"strings"
	"testing"
)

func TestWebPeopleOrder(t *testing.T) {
	ids := []string{"a", "b", "c", "d", "e"}
	for i, want := range []string{"eac", "cbd", "d", ""} {
		if got := strings.Join(orderedPersonPage(ids, "gone,e,a,c,e", nil, int64(i+1), 2), ""); got != want {
			t.Fatalf("page %d: %s", i, got)
		}
	}
}

func TestGroupedPeopleBeforePagination(t *testing.T) {
	ids := []string{"a", "b", "c", "d", "e", "f", "g"}
	headings := map[string]string{"a": "", "d": "Family", "e": "Friends", "f": "Family", "g": "Friends", "hidden": "Family"}
	for _, tc := range []struct {
		order string
		pages []string
	}{
		{"", []string{"dfe", "ega", "abc", "c", ""}},
		{"a,g,b,f,e,d,hidden", []string{"gef", "fda", "abc", "c", ""}},
	} {
		for i, want := range tc.pages {
			if got := strings.Join(orderedPersonPage(ids, tc.order, headings, int64(i+1), 2), ""); got != want {
				t.Fatalf("order %q page %d: %s, want %s", tc.order, i+1, got, want)
			}
		}
	}
}

func TestPeopleHeadingOrderAcrossPages(t *testing.T) {
	ids := []string{"a", "b", "c", "d", "e", "f"}
	headings := map[string]string{"a": "A", "b": "B", "c": "A", "d": "B", "f": "C", "hidden": "D", "headingOrder": `["D","B","A"]`}
	for i, want := range []string{"bdc", "caf", "fe", ""} {
		if got := strings.Join(orderedPersonPage(ids, "e,c,a,b", headings, int64(i+1), 2), ""); got != want {
			t.Fatalf("page %d: %q", i+1, got)
		}
	}
}
