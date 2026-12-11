package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestPrivateMediaMappings 保持最长挂载边界，不允许未知根、链接配置或父目录逃逸。
func TestPrivateMediaMappings(t *testing.T) {
	file := filepath.Join(t.TempDir(), "mounts.json")
	if err := os.WriteFile(file, []byte(`[{"Logical":"/media","Physical":"/volume1/photos"},{"Logical":"/media/nested","Physical":"/volume2/photos"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	maps, err := loadMappings(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ in, want string }{{"/media/photo.jpg", "/volume1/photos/photo.jpg"}, {"/media/nested/photo.jpg", "/volume2/photos/photo.jpg"}} {
		out, err := mappedPath(test.in, maps)
		if err != nil || out != test.want {
			t.Fatal(out, err)
		}
	}
	for _, path := range []string{"/media-other/photo.jpg", "/private/password", "/media/../private/file"} {
		if _, err = mappedPath(path, maps); err == nil {
			t.Fatal("Invalid media boundary accepted")
		}
	}
	link := file + "-link"
	if err = os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if _, err = loadMappings(link); err == nil {
		t.Fatal("Linked mapping accepted")
	}
}
