package postgres

import "testing"

func TestPhotoIndexedStem(t *testing.T) {
	for stem, want := range map[string]bool{"IMG_1234": true, "2026-03": true, "空洞骑士": false, "été-photo": false, "a!b%c": false, "RAW": false, "abc_d%": false} {
		if indexedPairStem.MatchString(stem) != want {
			t.Fatal(stem)
		}
	}
}
