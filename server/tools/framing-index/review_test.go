package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mental1104/immich/server/internal/ports"
)

func TestReviewScenes(t *testing.T) {
	rows := map[string]*asset{}
	add := func(id string, stamp int64, hash, color byte, aspect float64) {
		signature := append(bytes.Repeat([]byte{hash}, 8), bytes.Repeat([]byte{color}, 27)...)
		rows[id] = &asset{ID: id, Stamp: stamp, Review: &reviewRecord{Signature: signature, Aspect: aspect}}
	}
	add("first", 200, 0, 90, 1.5)
	add("near", 160, 1, 100, 1.5)
	add("boundary", 110, 0, 90, 1.5)
	add("drift", 109, 0, 90, 1.5)
	add("dissimilar", 188, 255, 90, 1.5)
	add("color", 150, 0, 180, 1.5)
	add("orientation", 200, 0, 90, .67)
	add("undated", 0, 0, 90, 1.5)
	rows["no-review"] = &asset{Stamp: 194}
	got := groupScenes(rows)
	if len(got) != 3 || got["near"] == "" || got["near"] != got["first"] || got["boundary"] != got["first"] {
		t.Fatalf("unexpected groups %v", got)
	}
	if again := groupScenes(rows); again["near"] != got["near"] {
		t.Fatal("unstable group")
	}
}

func TestReviewPublication(t *testing.T) {
	t.Chdir(t.TempDir())
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 64, 64))); err != nil {
		t.Fatal(err)
	}
	r := ports.PhotoReview{Role: "single", Light: "dark", Bands: []float64{10, 20, 70}, Spots: []ports.ReviewSpot{}, Picks: []int{0},
		Objects: []ports.ReviewObject{{ClassID: 10, Area: 12, Density: 3, Score: .75, X: .5, Y: .6, Outline: []ports.FramingPoint{{X: .3, Y: .4}, {X: .6, Y: .4}, {X: .6, Y: .7}}}},
		Heat:    base64.StdEncoding.EncodeToString(buf.Bytes())}
	encode := func(signature string) []byte {
		b, e := json.Marshal(map[string]any{"width": 800, "height": 600, "points": []detection{}, "review": r, "signature": signature})
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	a := &asset{ID: testID, Version: testVersion, Stamp: 200}
	rows := map[string]*asset{testID: a}
	if photoFlags(a) != 0 || len(photoQueue(rows, 0)) != 1 {
		t.Fatal("frame without prior theme skipped")
	}
	line := encode(strings.Repeat("fe", 35))
	if _, ok, err := acceptPhoto(a, line, "."); err != nil || !ok || a.Review == nil || len(photoQueue(rows, 1)) != 0 {
		t.Fatalf("review not committed %v", err)
	}
	prev := a.Review
	if _, ok, err := acceptPhoto(a, encode("abcd"), "."); ok || err != nil || a.Review != prev {
		t.Fatal("invalid signature replaced valid result")
	}
	if err := os.WriteFile("blocked", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := acceptPhoto(a, line, "blocked"); ok || err == nil || a.Review != prev {
		t.Fatal("failed write lost previous result")
	}
	r.Heat = "bad"
	if _, ok, _ := acceptPhoto(a, encode(""), "."); ok || a.Review != prev {
		t.Fatal("bad heat accepted")
	}
	if err := snapshot(context.Background(), state{Owner: testOwner, Rows: rows}, true, false); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", "file:snapshot.sqlite?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var summary, key string
	err = db.QueryRow("SELECT summary,detail FROM reviews WHERE owner=? AND id=? AND version=? AND role='single' AND light='dark' AND scene=''", testOwner, testID, testVersion).Scan(&summary, &key)
	if err != nil || key != prev.Detail || summary != prev.Summary || strings.Contains(summary, "outline") || strings.Contains(summary, "heat") {
		t.Fatalf("bad summary %v", err)
	}
	data, err := os.ReadFile(filepath.Join("reviews", key[:2], key+".json"))
	if err != nil || digest(string(data)) != key || !bytes.Contains(data, []byte("outline")) {
		t.Fatal("missing immutable detail")
	}
}

func TestReviewFirstBatch(t *testing.T) {
	rows := map[string]*asset{
		"old": {ID: "old", Stamp: 10}, "recent": {ID: "recent", Stamp: 30, Analysis: exampleAnalysis},
	}
	if reviewBatchLimit(rows, 1400) != 350 || reviewBatchLimit(rows, 24) != 24 || photoQueue(rows, 1)[0].ID != "recent" {
		t.Fatal("first batch should include recent previews regardless of legacy topics")
	}
	rows["recent"].Review = &reviewRecord{}
	if reviewBatchLimit(rows, 1400) != 1400 {
		t.Fatal("normal batch limit not restored")
	}
}
