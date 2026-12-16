package resolve

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstall(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Unimich.lua")
	if literal("a\"\n") != `"\097\034\010"` {
		t.Fatal("unsafe Lua literal")
	}
	for _, root := range []string{"A", "B"} {
		if err := install(dir, root, []string{"test"}); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), "local root = "+literal(root)) {
			t.Fatal(err)
		}
	}
	exportFile := filepath.Join(dir, "Unimich Export.lua")
	data, err := os.ReadFile(exportFile)
	if err != nil || !strings.HasPrefix(string(data), marker) || !strings.Contains(string(data), "RenderWithQuickExport") {
		t.Fatal("missing export script")
	}
	if err = os.WriteFile(exportFile, []byte("custom"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = install(dir, "C", nil); err == nil {
		t.Fatal("overwrote user export script")
	}
	if err = os.Remove(exportFile); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("user script"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := install(dir, "C", nil); err == nil {
		t.Fatal("overwrote user script")
	}
}
