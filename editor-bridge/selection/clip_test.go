package selection

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProbeClip(t *testing.T) {
	media := t.TempDir()
	id := "abc12345-1234-1234-1234-123456789012"
	dir := filepath.Join(media, "Resolve", "2026-12-18", "123456-ABCDEFGH", "Media", id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if found, err := ProbeClip(media); found || err != nil {
		t.Fatal(found, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "clip.MP4"), []byte("alias"), 0600); err != nil {
		t.Fatal(err)
	}
	if found, err := ProbeClip(media); !found || err == nil {
		t.Fatal("accepted missing original")
	}
	if err := os.Mkdir(filepath.Join(media, "Originals"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(media, "Originals", id+".mp4"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if found, err := ProbeClip(media); !found || err != nil {
		t.Fatal(found, err)
	}
}
