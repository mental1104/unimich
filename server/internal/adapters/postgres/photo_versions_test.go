package postgres

import (
	"testing"
	"time"
)

func TestVersionSet(t *testing.T) {
	model, stack, now := "camera", "existing", time.Now()
	a := photo{ID: "a", OriginalFileName: "IMG.NEF", OriginalPath: "/dir/IMG.NEF", Model: &model, DateTimeOriginal: &now, StackId: &stack}
	b := a
	b.ID = "b"
	b.OriginalFileName = "IMG.JPG"
	b.OriginalPath = "/dir/IMG.JPG"
	if !versionSet([]photo{a, b}) {
		t.Fatal("RAW pair")
	}
	c := b
	c.ID = "c"
	c.OriginalFileName = "other.JPG"
	c.OriginalPath = "/dir/other.JPG"
	c.DateTimeOriginal = nil
	if versionSet([]photo{a, b, c}) || versionSet([]photo{a}) {
		t.Fatal("unconfirmed stack")
	}
}
