package domain

import "testing"

func TestContentBinaryIdentity(t *testing.T) {
	a := ContentFileHint("123:40:4:10:20")
	if a == "" || a != ContentFileHint("999:40:4:10:20") {
		t.Fatal("mount number affected cache")
	}
	for _, bad := range []string{"", "broken:40:4:10:20", "123:41:4:10:20", "123:40:5:10:20", "123:40:4:11:20", "123:40:4:10:21"} {
		if a == ContentFileHint(bad) {
			t.Fatal("changed or invalid file state reused")
		}
	}
	x, _ := InspectContent([]byte("abcd"))
	y, _ := InspectContent([]byte("abce"))
	y.Fingerprint = x.Fingerprint
	if !x.MatchesFile(x) || x.MatchesFile(y) || (ContentEvidence{}).MatchesFile(ContentEvidence{}) {
		t.Fatal("full byte evidence required")
	}
}
