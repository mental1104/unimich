package storage

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mental1104/immich/server/internal/ports"
)

func reviewFile(t *testing.T, root string, data []byte) (string, string) {
	t.Helper()
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	path := filepath.Join(root, "reviews", digest[:2], digest+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return digest, path
}

func publishReview(t *testing.T, root, version string) string {
	t.Helper()
	staging := filepath.Join(root, "test.sqlite")
	db, err := sql.Open("sqlite3", staging)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
 CREATE TABLE photos(id TEXT PRIMARY KEY,owner TEXT,version TEXT,snow REAL,portrait REAL,analysis TEXT,stamp INTEGER);
 CREATE TABLE reviews(id TEXT PRIMARY KEY,owner TEXT,version TEXT,stamp INTEGER,role TEXT,light TEXT,scene TEXT,summary TEXT,detail TEXT);
 CREATE INDEX review_role ON reviews(owner,role,stamp DESC,id);
 CREATE INDEX review_light ON reviews(owner,light,stamp DESC,id);
 CREATE INDEX review_stamp ON reviews(owner,stamp DESC,id);
 CREATE INDEX review_scene ON reviews(owner,scene DESC,stamp DESC,id);`)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err = png.Encode(&buf, image.NewGray(image.Rect(0, 0, 64, 64))); err != nil {
		t.Fatal(err)
	}
	var first string
	for _, r := range []struct {
		id, owner, role, light, scene string
		stamp                         int
	}{
		{"a", "owner", "single", "bright", "scene1", 10},
		{"b", "owner", "group", "dark", "scene2", 10},
		{"c", "owner", "overall", "balanced", "scene1", 9},
		{"d", "owner", "uncertain", "layered", "", 8},
		{"e", "other", "single", "bright", "scene2", 11},
		{"f", "owner", "single", "dark", "scene2", 7},
	} {
		review := ports.PhotoReview{
			Role: r.role, Light: r.light, Bands: []float64{100, 50, 0}, A50: 10, Vertical: 12,
			Picks: []int{0}, Objects: []ports.ReviewObject{{ClassID: 10, Score: 0.5, Area: 1.5}},
			Spots: []ports.ReviewSpot{{X: 0, Y: 1, Mass: 14}},
		}
		summary, _ := json.Marshal(review)
		review.Heat = base64.StdEncoding.EncodeToString(buf.Bytes())
		review.Objects[0].Outline = []ports.FramingPoint{{}, {X: 1}, {Y: 1}}
		detail, _ := json.Marshal(review)
		digest, path := reviewFile(t, root, detail)
		if first == "" {
			first = path
		}
		if _, err = db.Exec("INSERT INTO reviews VALUES(?,?,?,?,?,?,?,?,?)", r.id, r.owner, version, r.stamp, r.role, r.light, r.scene, string(summary), digest); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(staging, filepath.Join(root, "current.sqlite")); err != nil {
		t.Fatal(err)
	}
	return first
}

func TestFramingReviewSnapshot(t *testing.T) {
	ctx := t.Context()
	s := NewFramingIndex(t.TempDir())
	check := func(filter string, offset, take int, want ...string) {
		t.Helper()
		entries, err := s.ReviewCandidates(ctx, "owner", ports.ReviewQuery{Filter: filter, Offset: offset}, take)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, e := range entries {
			ids = append(ids, e.ID)
			if e.Review.Heat != "" || e.Review.Objects[0].Outline != nil {
				t.Fatal("detail leaked in list")
			}
			if ports.ReviewRole(filter) && ((e.Choice == nil && e.Review.Role != filter) || (e.Choice != nil && e.Choice.Role != filter)) {
				t.Fatalf("incorrect effective role %+v", e)
			}
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("%s got %v want %v", filter, ids, want)
		}
	}
	missing := func(id, version string) {
		t.Helper()
		if _, err := s.ReadReview(ctx, "owner", id, version); !errors.Is(err, ports.ErrNotFound) {
			t.Fatalf("%s/%s: %v", id, version, err)
		}
	}
	check("all", 0, 5)
	missing("a", "v1")
	if files, err := os.ReadDir(s.root); err != nil || len(files) != 0 {
		t.Fatal("created files before snapshot")
	}
	publishFraming(t, s.root, "v1")
	check("single", 0, 5)
	missing("a", "v1")
	if err := s.Save(ctx, "owner", "a", "v1", ports.FramingCorrection{Topic: "snow", Label: "yes"}); err != nil {
		t.Fatal(err)
	}
	first := publishReview(t, s.root, "v1")
	check("all", 0, 5, "a", "b", "c", "d", "f")
	check("all", 1, 2, "b", "c")
	check("single", 0, 5, "a", "f")
	check("group", 0, 5, "b")
	check("overall", 0, 5, "c")
	check("uncertain", 0, 5, "d")
	check("bright", 0, 5, "a")
	check("dark", 0, 5, "b", "f")
	check("scenes", 0, 3, "b", "f", "a")
	check("scenes", 3, 3, "c")
	missing("e", "v1")
	missing("a", "v0")
	read := func(version string) ports.ReviewEntry {
		t.Helper()
		e, err := s.ReadReview(ctx, "owner", "a", version)
		if err != nil || e.Review.Heat == "" || len(e.Review.Objects[0].Outline) != 3 || e.Scene != "scene1" || e.Review.Role != "single" {
			t.Fatalf("detail %+v err %v", e, err)
		}
		return e
	}
	save := func(owner string, c *ports.ReviewChoice) {
		t.Helper()
		if err := s.SaveChoice(ctx, owner, "a", "v1", c); err != nil {
			t.Fatal(err)
		}
	}
	choice := &ports.ReviewChoice{Role: "group", Points: []ports.FramingPoint{{X: 1}, {Y: 1}}}
	save("other", choice)
	if read("v1").Choice != nil {
		t.Fatal("other owner choice")
	}
	save("owner", choice)
	check("single", 0, 5, "f")
	check("group", 0, 5, "a", "b")
	check("group", 1, 1, "b")
	check("bright", 0, 5, "a")
	if c := read("v1").Choice; c == nil || c.Role != "group" || !slices.Equal(c.Points, choice.Points) {
		t.Fatal("manual choice missing")
	}
	save("owner", &ports.ReviewChoice{Role: "overall", Points: []ports.FramingPoint{}})
	check("overall", 0, 5, "a", "c")
	save("owner", nil)
	check("single", 0, 5, "a", "f")
	if e, err := s.Read(ctx, "owner", "a", "v1"); err != nil || e.SnowLabel != "yes" || read("v1").Choice != nil {
		t.Fatal("choice reset affected original feedback")
	}
	save("owner", choice)
	publishReview(t, s.root, "v1")
	check("group", 0, 5, "a", "b")
	publishReview(t, s.root, "v2")
	check("group", 0, 5, "b")
	missing("a", "v1")
	if read("v2").Choice != nil {
		t.Fatal("old version inherited")
	}
	if err := os.Remove(first); err != nil {
		t.Fatal(err)
	}
	missing("a", "v2")
	check("all", 0, 5, "a", "b", "c", "d", "f")
}

func TestFramingReviewRejectBadDetail(t *testing.T) {
	s := NewFramingIndex(t.TempDir())
	path := publishReview(t, s.root, "v1")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.TrimSuffix(filepath.Base(path), ".json")
	reject := func(value string) {
		t.Helper()
		if err := s.loadReview(value, &ports.PhotoReview{}); !errors.Is(err, ports.ErrNotFound) {
			t.Fatalf("accepted bad detail %q: %v", value, err)
		}
	}
	reject("../" + digest)
	reject(strings.ToUpper(digest))
	for _, bad := range [][]byte{[]byte("invalid"), bytes.Repeat([]byte(" "), ports.PhotoReviewMaxBytes+1), bytes.Replace(raw, []byte(`"picks":[0]`), []byte(`"picks":[1]`), 1)} {
		badDigest, _ := reviewFile(t, s.root, bad)
		reject(badDigest)
	}
	if err = os.WriteFile(path, append(raw, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	reject(digest)
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	_, outside := reviewFile(t, t.TempDir(), raw)
	if err = os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	reject(digest)
}
