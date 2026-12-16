package selection

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReferenceBoundaries(t *testing.T) {
	mount, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"Photos", "Download/Photos/UploadReview"} {
		dir := filepath.Join(mount, folder)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "clip.MP4"), []byte("123"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(mount, "Download"), filepath.Join(mount, "Photos/escape")); err != nil {
		t.Fatal(err)
	}
	const prefix = "/mnt/synology-photos/"
	dst := filepath.Join(mount, "selected.mp4")
	for _, path := range []string{"/data/clip.MP4", prefix + "../Photos/clip.MP4", prefix + "missing.mp4", prefix + "escape/Photos/UploadReview/clip.MP4"} {
		if reference(mount, path, dst, 3) == nil {
			t.Fatal("accepted", path)
		}
	}
	if reference(mount, prefix+"clip.MP4", dst, 4) == nil {
		t.Fatal("wrong size")
	}
	if err := reference(mount, prefix+"ImmichUploadReview/clip.MP4", dst, 3); err != nil {
		t.Fatal(err)
	}
	if path, err := os.Readlink(dst); err != nil || path != filepath.Join(mount, "Download/Photos/UploadReview/clip.MP4") {
		t.Fatal(path, err)
	}
}
