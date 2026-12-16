package affinity

import (
	"slices"
	"testing"

	"github.com/mental1104/unimich/editor-bridge/selection"
)

func TestCommand(t *testing.T) {
	batch := selection.Selection{Lines: []string{"video\tMedia/video/clip.mov"}}
	if _, err := command(batch); err == nil {
		t.Fatal("accepted video-only selection")
	}
	batch.Photos = []string{"/试片 B/山 01.jpg", "/试片 B/山 02.jpg"}
	cmd, err := command(batch)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cmd.Args, []string{"open", "-a", "Affinity", batch.Photos[0], batch.Photos[1]}) {
		t.Fatal(cmd.Args)
	}
}
