package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHLSOrphanSweep(t *testing.T) {
	const id = "abcde123-4567-4567-8567-123456789012"
	for _, tc := range []string{"old", "leased", "unknown", "link", "recent", "busy", "dbfailure", "wrong-shard", "batch"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			files := NewWorkerHLSDirectories("", dir)
			shard := "ab"
			if tc == "wrong-shard" {
				shard = "ff"
			}
			path := filepath.Join(dir, id, shard, "cd", id)
			variant := filepath.Join(path, "19")
			if err := os.MkdirAll(variant, 0700); err != nil {
				t.Fatal(err)
			}
			name := "seg_0.m4s"
			if tc == "unknown" {
				name = "photo.jpg"
			}
			if tc == "batch" {
				variant = filepath.Join(variant, ".batch-123")
				if err := os.Mkdir(variant, 0700); err != nil {
					t.Fatal(err)
				}
				name = "init.mp4.tmp"
			}
			file := filepath.Join(variant, name)
			if err := os.WriteFile(file, []byte("test"), 0600); err != nil {
				t.Fatal(err)
			}
			if tc == "link" {
				if err := os.Symlink(dir, filepath.Join(variant, "seg_1.m4s")); err != nil {
					t.Fatal(err)
				}
			}
			old := time.Now().Add(-time.Hour)
			if err := filepath.Walk(path, func(p string, info os.FileInfo, err error) error {
				if err != nil {
					return err
				}
				if info.Mode()&os.ModeSymlink != 0 || tc == "recent" && p == file {
					return nil
				}
				return os.Chtimes(p, old, old)
			}); err != nil {
				t.Fatal(err)
			}
			n, err := files.SweepHLSCache(t.Context(), time.Now().Add(-30*time.Minute), func(ctx context.Context, key string, remove func() error) error {
				if key != id {
					t.Fatal(key)
				}
				switch tc {
				case "leased":
					return nil
				case "dbfailure":
					return errors.New("unavailable")
				case "busy":
					if err := os.Chtimes(file, time.Now(), time.Now()); err != nil {
						t.Fatal(err)
					}
				}
				return remove()
			})
			_, stat := os.Stat(file)
			want := tc == "old" || tc == "batch"
			if (err != nil) != (tc == "dbfailure") || want != (n == 1) || want != os.IsNotExist(stat) {
				t.Fatalf("removed=%v err=%v stat=%v", n, err, stat)
			}
		})
	}
}

func TestHLSCacheLimit(t *testing.T) {
	dir := t.TempDir()
	files := NewWorkerHLSDirectories("", dir)
	if err := os.WriteFile(filepath.Join(dir, "sparse"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(filepath.Join(dir, "sparse"), hlsBudget); err != nil {
		t.Fatal(err)
	}
	if files.AllowHLSBatch(t.Context(), true) || files.AllowHLSBatch(t.Context(), false) {
		t.Fatal("full cache")
	}
	if _, err := NewWorkerHLSDirectories(dir, "").SweepHLSCache(t.Context(), time.Now(), nil); err == nil {
		t.Fatal("scanned media root")
	}
}

func TestHLSCacheReservesSpaceForHD(t *testing.T) {
	dir := t.TempDir()
	files := NewWorkerHLSDirectories("", dir)
	path := filepath.Join(dir, "sparse")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, hlsBudget-400_000_000); err != nil {
		t.Fatal(err)
	}
	if files.AllowHLSBatch(t.Context(), true) || !files.AllowHLSBatch(t.Context(), false) {
		t.Fatal("expected only HD to be admitted")
	}
	if err := os.Truncate(path, hlsBudget-64_000_000); err != nil {
		t.Fatal(err)
	}
	if files.AllowHLSBatch(t.Context(), false) {
		t.Fatal("HD reserve exhausted")
	}
}
