//go:build linux

package storage

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

const pendingTestShot = "20260802152344_1.JPG"

func pendingTestDigests(b []byte) PendingDigests {
	one, two := sha1.Sum(b), sha256.Sum256(b)
	return PendingDigests{one[:], two[:]}
}

func pendingTestPaths(t *testing.T) (string, string, PendingDigests) {
	t.Helper()
	root := t.TempDir()
	left, right := filepath.Join(root, "old"), filepath.Join(root, "new")
	for _, parent := range []string{left, right} {
		if err := os.Mkdir(parent, 0700); err != nil {
			t.Fatal(err)
		}
	}
	from, to := filepath.Join(left, pendingTestShot), filepath.Join(right, pendingTestShot)
	b := bytes.Repeat([]byte("test-only"), 10000)
	if err := os.WriteFile(from, b, 0600); err != nil {
		t.Fatal(err)
	}
	return from, to, pendingTestDigests(b)
}

func TestPendingFileMove(t *testing.T) {
	for _, test := range []string{"folder", "prefix"} {
		t.Run(test, func(t *testing.T) {
			from, to, sum := pendingTestPaths(t)
			info, err := os.Stat(from)
			if err != nil {
				t.Fatal(err)
			}
			if test == "prefix" {
				to = filepath.Join(filepath.Dir(from), "1234567_"+pendingTestShot)
			}
			check := func(exists, missing string) {
				t.Helper()
				current, err := os.Stat(exists)
				if err != nil || !os.SameFile(current, info) {
					t.Fatal("original changed", err)
				}
				if _, err = os.Lstat(missing); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("unexpected file", err)
				}
			}
			if err = CheckPendingFile(t.Context(), from, to, sum); err != nil {
				t.Fatal(err)
			}
			check(from, to)
			if err = MovePendingFile(t.Context(), from, to, sum); err != nil {
				t.Fatal(err)
			}
			check(to, from)
		})
	}
}

func TestPendingFileGuards(t *testing.T) {
	for _, test := range []string{"invalid-size", "wrong-content", "wrong-sha1", "oversized", "other-name", "dotdot", "double-slash", "relative", "missing-parent", "source-symlink", "target-symlink", "leaf-symlink", "hardlink", "source-sidecar", "target-sidecar", "live-pair", "raw-pair", "conflict", "cancelled", "existing-prefix", "wrong-prefix", "cross-rename", "bad-time", "unsupported", "fifo"} {
		t.Run(test, func(t *testing.T) {
			from, to, sum := pendingTestPaths(t)
			src, dst := from, to
			ctx := t.Context()
			guard := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			put := func(path string) { guard(os.WriteFile(path, []byte("test-only"), 0600)) }
			switch test {
			case "invalid-size":
				sum.SHA256 = sum.SHA256[:8]
			case "wrong-content":
				sum.SHA256[0] ^= 1
			case "wrong-sha1":
				sum.SHA1[0] ^= 1
			case "oversized":
				guard(os.Truncate(from, 64*1024*1024+1))
			case "other-name":
				to += ".jpg"
			case "dotdot":
				to = filepath.Dir(to) + "/../new/" + pendingTestShot
			case "double-slash":
				to = "/" + to
			case "relative":
				to = pendingTestShot
			case "missing-parent":
				to = filepath.Join(filepath.Dir(to), "missing", pendingTestShot)
			case "source-symlink", "target-symlink":
				root := filepath.Dir(filepath.Dir(from))
				alias := root + "-symlink"
				guard(os.Symlink(root, alias))
				t.Cleanup(func() { _ = os.Remove(alias) })
				if test == "source-symlink" {
					from = strings.Replace(from, root, alias, 1)
				} else {
					to = strings.Replace(to, root, alias, 1)
				}
			case "leaf-symlink":
				guard(os.Symlink("missing", to))
			case "hardlink":
				guard(os.Link(src, src+".extra-identity.bin"))
			case "source-sidecar":
				put(from + ".XmP")
			case "target-sidecar":
				put(strings.TrimSuffix(to, ".JPG") + ".xmp")
			case "live-pair":
				put(strings.TrimSuffix(to, ".JPG") + ".MOV")
			case "raw-pair":
				put(strings.TrimSuffix(from, ".JPG") + ".NEF")
			case "conflict":
				put(to)
			case "cancelled":
				child, cancel := context.WithCancel(ctx)
				cancel()
				ctx = child
			case "existing-prefix":
				to = filepath.Join(filepath.Dir(from), "1234_"+pendingTestShot)
				put(to)
			case "wrong-prefix":
				to = filepath.Join(filepath.Dir(from), "xyz_"+pendingTestShot)
			case "cross-rename":
				to = filepath.Join(filepath.Dir(to), "1234_"+pendingTestShot)
			case "bad-time":
				from = filepath.Join(filepath.Dir(from), "20261399999999_1.JPG")
				guard(os.Rename(src, from))
				src = from
				to = filepath.Join(filepath.Dir(from), "1234_"+filepath.Base(from))
			case "unsupported":
				from = from + ".xmp"
				guard(os.Rename(src, from))
				src = from
				to = to + ".xmp"
			case "fifo":
				guard(os.Rename(src, src+".extra-identity.bin"))
				src += ".extra-identity.bin"
				guard(unix.Mkfifo(from, 0600))
			}
			before, err := os.ReadFile(src)
			guard(err)
			if err = CheckPendingFile(ctx, from, to, sum); err == nil {
				t.Fatal("unsafe preview")
			}
			if err = MovePendingFile(ctx, from, to, sum); err == nil {
				t.Fatal("unsafe move")
			}
			after, err := os.ReadFile(src)
			guard(err)
			if !bytes.Equal(before, after) {
				t.Fatal("original changed")
			}
			if test == "conflict" || test == "existing-prefix" {
				other, err := os.ReadFile(to)
				guard(err)
				if string(other) != "test-only" {
					t.Fatal("existing file overwritten")
				}
			} else if test != "leaf-symlink" {
				if _, err = os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("destination created", err)
				}
			}
		})
	}
}

func TestPendingFileRecheck(t *testing.T) {
	from, to, sum := pendingTestPaths(t)
	if err := CheckPendingFile(t.Context(), from, to, sum); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(from, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := MovePendingFile(t.Context(), from, to, sum); err == nil {
		t.Fatal("changed source accepted")
	}
	if b, err := os.ReadFile(from); err != nil || string(b) != "replacement" {
		t.Fatal(err)
	}
}

func TestPendingFileCrossMount(t *testing.T) {
	from, _, sum := pendingTestPaths(t)
	root, err := os.MkdirTemp("/dev/shm", "pending-test")
	if err != nil {
		t.Skip("no temporary secondary mount")
	}
	defer os.RemoveAll(root)
	to := filepath.Join(root, pendingTestShot)
	if err = CheckPendingFile(t.Context(), from, to, sum); !errors.Is(err, unix.EXDEV) {
		t.Fatal("expected cross-mount rejection", err)
	}
	if err = MovePendingFile(t.Context(), from, to, sum); !errors.Is(err, unix.EXDEV) {
		t.Fatal("expected cross-mount rejection", err)
	}
}

func TestPendingFileConcurrent(t *testing.T) {
	// 两次预览时目标都为空，最终只能移动一份原片。
	one, to, a := pendingTestPaths(t)
	two, _, _ := pendingTestPaths(t)
	b := pendingTestDigests([]byte("alternate"))
	if err := os.WriteFile(two, []byte("alternate"), 0600); err != nil {
		t.Fatal(err)
	}
	inputs := map[string]PendingDigests{one: a, two: b}
	start := make(chan struct{})
	done := make(chan error, 2)
	for from, checksum := range inputs {
		if err := CheckPendingFile(t.Context(), from, to, checksum); err != nil {
			t.Fatal(err)
		}
		go func() {
			<-start
			done <- MovePendingFile(t.Context(), from, to, checksum)
		}()
	}
	close(start)
	first, second := <-done, <-done
	if (first == nil) == (second == nil) {
		t.Fatal("expected exactly one successful move", first, second)
	}
	retained := 0
	for from, sum := range inputs {
		data, err := os.ReadFile(from)
		if errors.Is(err, os.ErrNotExist) {
			data, err = os.ReadFile(to)
		} else {
			retained++
		}
		if err != nil {
			t.Fatal(err)
		}
		sha1sum, sha256sum := sha1.Sum(data), sha256.Sum256(data)
		if !bytes.Equal(sha1sum[:], sum.SHA1) || !bytes.Equal(sha256sum[:], sum.SHA256) {
			t.Fatal("original modified")
		}
	}
	if retained != 1 {
		t.Fatal("expected untouched source")
	}
}
