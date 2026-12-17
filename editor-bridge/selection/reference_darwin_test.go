package selection

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// 可选实机回归：每行传入一个尚未通过 SMB 打开的 NEF UUID|字节数。只读，不打印素材信息。
func TestSMBDirectoryCache(t *testing.T) {
	rows := strings.Fields(os.Getenv("UNIMICH_NEF_TEST"))
	if len(rows) == 0 {
		t.Skip("no SMB fixtures")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "NAS", "UnimichUUID", "Originals")
	if _, err := os.ReadDir(dir); err != nil {
		t.Fatal("cannot enumerate share")
	}
	misses := 0
	for i, row := range rows {
		id, n, _ := strings.Cut(row, "|")
		size, err := strconv.ParseInt(n, 10, 64)
		if err != nil || size <= 0 || !uuid.MatchString(id) {
			t.Fatal("bad fixture")
		}
		if _, err := os.Lstat(filepath.Join(dir, id+".nef")); os.IsNotExist(err) {
			misses++
		}
		if _, err := source(dir, id, "test.NEF", size); err != nil {
			t.Errorf("cannot read fixture %d", i)
		}
	}
	t.Logf("directory cache misses: %d/%d", misses, len(rows))
	if misses == 0 {
		t.Skip("no cold entries, retry with fresh UUIDs")
	}
}
