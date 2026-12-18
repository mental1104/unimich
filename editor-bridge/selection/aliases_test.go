//go:build !windows

package selection

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveAliases(t *testing.T) {
	home := t.TempDir()
	const id = "00000000-0000-4000-8000-000000000001"
	const batch = "2026-01-02/030405-ABCDEF23"
	const name = "旅途 ' $(exit 1).MP4"
	rel := "Media/" + id + "/" + name
	root := filepath.Join(home, "Unimich Media", batch)
	target := filepath.Join(home, "NAS/UnimichUUID/Originals", id+".mp4")
	nas := filepath.Join(home, "UnimichMedia")
	original := filepath.Join(nas, "Originals", id+".mp4")
	for _, dir := range []string{filepath.Dir(original), filepath.Dir(filepath.Join(root, rel))} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(original, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, rel)); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(root, "selection.tsv")
	if err := os.WriteFile(manifest, []byte(id+"\t"+rel+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	input, err := aliasInput(home, root)
	if err != nil {
		t.Fatal(err)
	}
	publish := func() error {
		cmd := exec.Command("sh", "-c", aliasScript)
		cmd.Env = append(os.Environ(), "HOME="+home)
		cmd.Stdin = strings.NewReader(input)
		return cmd.Run()
	}
	for range 2 {
		if err := publish(); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(nas, "Resolve", batch, rel)
	if b, e := os.ReadFile(link); e != nil || string(b) != "test" {
		t.Fatal("unreadable reference", e)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(link, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if publish() == nil {
		t.Fatal("accepted conflicting file")
	}
	if b, _ := os.ReadFile(link); string(b) != "keep" {
		t.Fatal("overwrote existing file")
	}
	if _, e := aliasInput(home, filepath.Dir(root)); e == nil {
		t.Fatal("invalid batch path")
	}
	if err := os.WriteFile(manifest, []byte(id+"\tMedia/../x.mp4\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, e := aliasInput(home, root); e == nil {
		t.Fatal("invalid media path")
	}
	if err := os.Rename(filepath.Join(nas, "Resolve"), filepath.Join(nas, "Backup")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("Backup", filepath.Join(nas, "Resolve")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(nas, "Backup", batch, rel)); err != nil {
		t.Fatal(err)
	}
	if publish() == nil {
		t.Fatal("followed directory symlink")
	}
}
