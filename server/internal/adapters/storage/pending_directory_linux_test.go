//go:build linux

package storage

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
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

func TestPendingLargeVideoMove(t *testing.T) {
	root := t.TempDir()
	old, next := filepath.Join(root, "old"), filepath.Join(root, "new")
	for _, dir := range []string{old, next} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	from, to := filepath.Join(old, "sample.mov"), filepath.Join(next, "sample.mov")
	file, err := os.OpenFile(from, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Truncate(64*1024*1024 + 1); err != nil {
		t.Fatal(err)
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	one, two := sha1.New(), sha256.New()
	if _, err = io.Copy(io.MultiWriter(one, two), file); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	sum := PendingDigests{one.Sum(nil), two.Sum(nil)}
	wrong := PendingDigests{sum.SHA1, bytes.Clone(sum.SHA256)}
	wrong.SHA256[0] ^= 1
	if err = CheckPendingFile(t.Context(), from, to, wrong); err == nil {
		t.Fatal("wrong digest accepted")
	}
	if err = MovePendingFile(t.Context(), from, to, sum); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(from); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("source remains", err)
	}
	if info, err := os.Stat(to); err != nil || info.Size() != 64*1024*1024+1 {
		t.Fatal("target missing or changed", err)
	}
}

func TestPendingIndependentFiles(t *testing.T) {
	for _, scenario := range []string{"independent", "wrong-hash", "missing-proof", "extra-sidecar", "symlink", "hardlink"} {
		t.Run(scenario, func(t *testing.T) {
			from, to, sum := pendingTestPaths(t)
			peer := strings.TrimSuffix(from, filepath.Ext(from)) + ".mp4"
			content := []byte("independently indexed video")
			if err := os.WriteFile(peer, content, 0600); err != nil {
				t.Fatal(err)
			}
			peerSum := pendingTestDigests(content)
			proof := []PendingIndependentFile{{Name: filepath.Base(peer), SHA1: peerSum.SHA1, SHA256: peerSum.SHA256}}
			switch scenario {
			case "wrong-hash":
				proof[0].SHA256[0] ^= 1
			case "missing-proof":
				proof = nil
			case "extra-sidecar":
				if err := os.WriteFile(from+".xmp", []byte("sidecar"), 0600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Remove(peer); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(from, peer); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				if err := os.Link(peer, peer+".other"); err != nil {
					t.Fatal(err)
				}
			}
			names, err := PendingCompanionNames(t.Context(), from)
			if err != nil || len(names) == 0 {
				t.Fatal("missing candidate", err)
			}
			err = CheckPendingFileIndependent(t.Context(), from, to, sum, proof)
			if scenario != "independent" {
				if err == nil {
					t.Fatal("unsafe candidate accepted")
				}
				if _, err := os.Stat(from); err != nil {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = MovePendingFileIndependent(t.Context(), from, to, sum, proof); err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(peer); err != nil || !bytes.Equal(b, content) {
				t.Fatal("independent file changed", err)
			}
			if _, err := os.Stat(to); err != nil {
				t.Fatal(err)
			}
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
	content, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(from)
	if err != nil {
		t.Fatal(err)
	}
	if err = CheckPendingFile(t.Context(), from, to, sum); err != nil {
		t.Fatal("cross-mount preview", err)
	}
	if err = MovePendingFile(t.Context(), from, to, sum); err != nil {
		t.Fatal("cross-mount move", err)
	}
	if _, err = os.Stat(from); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("source remains", err)
	}
	got, err := os.ReadFile(to)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatal("destination differs", err)
	}
	after, err := os.Stat(to)
	if err != nil || after.Mode() != info.Mode() || !after.ModTime().Equal(info.ModTime()) {
		t.Fatal("metadata differs", err)
	}
}

func TestPendingIndependentCrossMount(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprintf("peer-changed-%t", changed), func(t *testing.T) {
			from, _, sum := pendingTestPaths(t)
			root, err := os.MkdirTemp("/dev/shm", "pending-independent")
			if err != nil {
				t.Skip("no temporary secondary mount")
			}
			defer os.RemoveAll(root)
			to := filepath.Join(root, pendingTestShot)
			peer := strings.TrimSuffix(from, filepath.Ext(from)) + ".mp4"
			body := []byte("independent video")
			if err = os.WriteFile(peer, body, 0600); err != nil {
				t.Fatal(err)
			}
			ps := pendingTestDigests(body)
			proof := []PendingIndependentFile{{Name: filepath.Base(peer), SHA1: ps.SHA1, SHA256: ps.SHA256}}
			if err = CheckPendingFileIndependent(t.Context(), from, to, sum, proof); err != nil {
				t.Fatal(err)
			}
			if !changed {
				if err = MovePendingFileIndependent(t.Context(), from, to, sum, proof); err != nil {
					t.Fatal(err)
				}
				if b, e := os.ReadFile(peer); e != nil || !bytes.Equal(b, body) {
					t.Fatal("peer changed", e)
				}
				if _, e := os.Stat(to); e != nil {
					t.Fatal(e)
				}
				return
			}
			src, _, err := pendingParent(from)
			if err != nil {
				t.Fatal(err)
			}
			defer src.Close()
			dst, _, err := pendingParent(to)
			if err != nil {
				t.Fatal(err)
			}
			defer dst.Close()
			before, err := pendingStat(int(src.Fd()), filepath.Base(from), false)
			if err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(from)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			err = copyPendingAcrossMountsIndependent(t.Context(), file, src, dst, from, to, before, sum, true, func(stage string) error {
				if stage == "copied" {
					return os.WriteFile(peer, []byte("replacement"), 0600)
				}
				return nil
			}, proof)
			if err == nil {
				t.Fatal("changed peer accepted")
			}
			if _, err = os.Stat(from); err != nil {
				t.Fatal("source lost", err)
			}
			if _, err = os.Stat(to); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("destination published", err)
			}
		})
	}
}

func TestPendingCrossMountRecovery(t *testing.T) {
	for _, point := range []string{"published", "unlinked"} {
		t.Run(point, func(t *testing.T) {
			from, _, sum := pendingTestPaths(t)
			root, err := os.MkdirTemp("/dev/shm", "pending-recovery")
			if err != nil {
				t.Skip("no temporary secondary mount")
			}
			defer os.RemoveAll(root)
			to := filepath.Join(root, pendingTestShot)
			src, _, err := pendingParent(from)
			if err != nil {
				t.Fatal(err)
			}
			defer src.Close()
			dst, _, err := pendingParent(to)
			if err != nil {
				t.Fatal(err)
			}
			defer dst.Close()
			before, err := pendingStat(int(src.Fd()), filepath.Base(from), false)
			if err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(from)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			err = copyPendingAcrossMounts(t.Context(), file, src, dst, from, to, before, sum, true, func(name string) error {
				if name == point {
					return errors.New("injected interruption")
				}
				return nil
			})
			if !errors.Is(err, ErrPendingPublished) {
				t.Fatalf("missing recovery state: %v", err)
			}
			if b, e := os.ReadFile(to); e != nil || !bytes.Equal(pendingTestDigests(b).SHA256, sum.SHA256) {
				t.Fatal("published copy missing", e)
			}
			_, e := os.Stat(from)
			if (point == "published" && e != nil) || (point == "unlinked" && !errors.Is(e, os.ErrNotExist)) {
				t.Fatal("source state", e)
			}
		})
	}
}

func TestPendingCrossMountRejectsAttributes(t *testing.T) {
	from, _, sum := pendingTestPaths(t)
	root, err := os.MkdirTemp("/dev/shm", "pending-xattr")
	if err != nil {
		t.Skip("no temporary secondary mount")
	}
	defer os.RemoveAll(root)
	if err = unix.Setxattr(from, "user.pending-test", []byte("preserve"), 0); err != nil {
		t.Skip("xattrs unavailable")
	}
	to := filepath.Join(root, pendingTestShot)
	if err = CheckPendingFile(t.Context(), from, to, sum); !errors.Is(err, unix.ENOTSUP) {
		t.Fatalf("attribute accepted: %v", err)
	}
	if _, err = os.Stat(from); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(to); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("destination created", err)
	}
}

func TestPendingXattrReportedCapacity(t *testing.T) {
	list := func(actual int) func([]byte) (int, error) {
		return func(buf []byte) (int, error) {
			if buf == nil {
				return 55, nil
			}
			return actual, nil
		}
	}
	if !pendingNoXattrsWith(list(0)) {
		t.Fatal("empty list reported as nonempty")
	}
	if pendingNoXattrsWith(list(1)) {
		t.Fatal("nonempty list accepted")
	}
	if pendingNoXattrsWith(func([]byte) (int, error) { return 0, unix.EIO }) {
		t.Fatal("read error accepted")
	}
}

func TestPendingCrossMountRaces(t *testing.T) {
	for _, scenario := range []string{"source-changed", "destination-created", "published-changed"} {
		t.Run(scenario, func(t *testing.T) {
			from, _, sum := pendingTestPaths(t)
			root, err := os.MkdirTemp("/dev/shm", "pending-race")
			if err != nil {
				t.Skip("no temporary secondary mount")
			}
			defer os.RemoveAll(root)
			to := filepath.Join(root, pendingTestShot)
			src, _, err := pendingParent(from)
			if err != nil {
				t.Fatal(err)
			}
			defer src.Close()
			dst, _, err := pendingParent(to)
			if err != nil {
				t.Fatal(err)
			}
			defer dst.Close()
			before, err := pendingStat(int(src.Fd()), filepath.Base(from), false)
			if err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(from)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			err = copyPendingAcrossMounts(t.Context(), file, src, dst, from, to, before, sum, true, func(point string) error {
				if point == "published" && scenario == "published-changed" {
					return os.WriteFile(to, []byte("tampered target"), 0600)
				}
				if point == "copied" {
					if scenario == "source-changed" {
						return os.WriteFile(from, []byte("replacement"), 0600)
					}
					if scenario == "destination-created" {
						return os.WriteFile(to, []byte("other target"), 0600)
					}
				}
				return nil
			})
			if err == nil || errors.Is(err, ErrPendingPublished) != (scenario == "published-changed") {
				t.Fatalf("race not safely rejected: %v", err)
			}
			if _, err = os.Stat(PendingTransferPath(from, to)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("staging file remains", err)
			}
			if scenario == "destination-created" {
				if b, e := os.ReadFile(to); e != nil || string(b) != "other target" {
					t.Fatal("target overwritten", e)
				}
			} else if scenario == "source-changed" {
				if _, err = os.Stat(to); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("unexpected target", err)
				}
			}
			if _, err = os.Stat(from); err != nil {
				t.Fatal("source missing", err)
			}
			if scenario != "source-changed" {
				b, e := os.ReadFile(from)
				if e != nil || !bytes.Equal(pendingTestDigests(b).SHA256, sum.SHA256) {
					t.Fatal("source changed", e)
				}
			}
		})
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
