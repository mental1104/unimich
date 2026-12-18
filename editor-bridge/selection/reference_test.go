package selection

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUUIDReference(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	dir := t.TempDir()
	path := filepath.Join(dir, id+".mov")
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"old.mov", "renamed.MOV"} {
		if got, err := source(dir, id, name, 3); got != path || err != nil {
			t.Fatal(got, err)
		}
	}
	if _, err := source(dir, id, "a.mov", 4); err == nil {
		t.Fatal("wrong size")
	}
	if _, err := source(dir, "../"+id, "a.mov", 0); err == nil {
		t.Fatal("escape")
	}
	if err := os.Symlink(path, filepath.Join(dir, id+".jpg")); err != nil {
		t.Fatal(err)
	}
	if _, err := source(dir, id, "a.jpg", 3); err == nil {
		t.Fatal("symbolic link")
	}
}

func TestResolveMountIdentity(t *testing.T) {
	const dir = "/Users/test user/NAS/UnimichUUID"
	const remote = "//192.168.1.5/home/UnimichMedia"
	for _, tc := range []struct {
		source, flags string
		ready, used   bool
	}{
		{"//user@192.168.1.5/home/UnimichMedia", "smbfs, nodev, read-only, nobrowse", true, true},
		{remote, "smbfs, read-only", true, true},
		{remote, "smbfs, nodev", false, true},
		{remote, "apfs, read-only", false, true},
		{"//other/home", "smbfs, read-only", false, true},
	} {
		line := tc.source + " on " + dir + " (" + tc.flags + ")\n"
		if ok, used := mountState(line, dir, remote); ok != tc.ready || used != tc.used {
			t.Fatal(line, ok, used)
		}
		if ok, used := mountState(line, dir+"2", remote); ok || used {
			t.Fatal("prefix matched")
		}
	}
}
