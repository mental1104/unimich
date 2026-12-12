package application

import "testing"

func TestThumbnailLongEdge(t *testing.T) {
	for _, tt := range [][4]int{{4032, 3024, 250, 250}, {3024, 4032, 1440, 1440}, {327, 65475, 250, 40}, {65475, 327, 1440, 40}, {300, 64000, 0, 0}, {100, 100, 250, 250}} {
		if got := boundedThumbnailSize(tt[0], tt[1], tt[2]); got != tt[3] {
			t.Errorf("%v: %d", tt, got)
		}
	}
}
