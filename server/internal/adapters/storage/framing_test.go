package storage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mental1104/immich/server/internal/ports"
)

func publishFraming(t *testing.T, root, version string) {
	t.Helper()
	path := filepath.Join(root, "new.sqlite")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
 CREATE TABLE photos(id TEXT PRIMARY KEY,owner TEXT,version TEXT,snow REAL,portrait REAL,analysis TEXT,stamp INTEGER);
 CREATE INDEX snow_rank ON photos(owner,snow DESC,stamp DESC,id);
 INSERT INTO photos VALUES
 ('a','owner','v1',0.65,0.1,'{"width":200,"height":100,"points":[{"kind":"peak","x":0.1,"y":0.2,"confidence":0.4}]}',1),
 ('b','owner','v1',0.64,0.66,'',2),
 ('c','owner','v1',0.35,0.2,'',3),
 ('d','owner','v1',0.349,0.8,'',4),
 ('e','other','v1',1.0,0.99,'',5),
 ('f','owner','v1',0.65,0.0,'invalid',6)`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE photos SET version=?", version); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0400); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(path, filepath.Join(root, "current.sqlite")); err != nil {
		t.Fatal(err)
	}
}

func TestFramingSnapshot(t *testing.T) {
	ctx := t.Context()
	s := NewFramingIndex(t.TempDir())
	read := func(id, version string) ports.FramingEntry {
		t.Helper()
		entry, err := s.Read(ctx, "owner", id, version)
		if err != nil {
			t.Fatal(err)
		}
		return entry
	}
	check := func(topic, mode string, offset, take int, want ...string) {
		t.Helper()
		entries, err := s.Candidates(ctx, "owner", ports.FramingQuery{Topic: topic, Mode: mode, Offset: offset}, take)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, entry := range entries {
			ids = append(ids, entry.ID)
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("%s %s got %v want %v", topic, mode, ids, want)
		}
	}
	if e := read("a", "v1"); e.Analysis != nil || e.ID != "a" || e.Version != "v1" {
		t.Fatalf("empty: %+v", e)
	}
	check("snow", "all", 0, 10)
	if files, err := os.ReadDir(s.root); err != nil || len(files) > 0 {
		t.Fatal("GET created files")
	}
	publishFraming(t, s.root, "v1")
	check("snow", "featured", 0, 10, "f", "a")
	check("portrait", "featured", 0, 10, "d", "b")
	check("snow", "all", 1, 2, "a", "b")
	check("snow", "review", 0, 10, "b", "c")
	if a := read("a", "v1").Analysis; a == nil || len(a.Points) != 1 || a.Points[0].X != 0.1 || a.Points[0].Kind != "peak" {
		t.Fatalf("analysis %+v", a)
	}
	if read("a", "v0").Analysis != nil || read("f", "v1").Analysis != nil || read("e", "v1").Snow != 0 {
		t.Fatal("wrong version, malformed analysis or other user")
	}
	db, err := s.open(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("UPDATE snapshot.photos SET snow=1"); err == nil {
		t.Fatal("writable snapshot")
	}
	save := func(id, label string) {
		t.Helper()
		if err := s.Save(ctx, "owner", id, "v1", ports.FramingCorrection{Topic: "snow", Label: label}); err != nil {
			t.Fatal(err)
		}
	}
	save("g", "yes")
	save("c", "example")
	save("b", "unsure")
	save("a", "no")
	check("snow", "featured", 0, 10, "c", "g", "f")
	check("snow", "all", 0, 10, "c", "g", "f", "b")
	check("snow", "all", 1, 2, "g", "f")
	check("snow", "all", 2, 2, "f", "b")
	check("snow", "all", 3, 1, "b")
	check("snow", "all", 4, 1)
	check("snow", "review", 0, 10)
	check("portrait", "featured", 0, 10, "d", "b")
	save("a", "reset")
	check("snow", "featured", 0, 10, "c", "g", "f", "a")
	if err := s.Save(ctx, "other", "a", "v1", ports.FramingCorrection{Topic: "portrait", Label: "no"}); err != nil {
		t.Fatal(err)
	}
	if read("a", "v1").PortraitLabel != "" {
		t.Fatal("other owner feedback")
	}
	publishFraming(t, s.root, "v2")
	if read("a", "v2").Analysis == nil || read("c", "v2").SnowLabel != "" || read("a", "v1").Analysis != nil {
		t.Fatal("replacement snapshot or stale label")
	}
	var v string
	if err = db.QueryRow("SELECT version FROM photos WHERE id='a'").Scan(&v); err != nil || v != "v1" {
		t.Fatalf("previous snapshot %v %s", err, v)
	}
}

func TestFramingBatch(t *testing.T) {
	ctx := t.Context()
	s := NewFramingIndex(t.TempDir())
	publishFraming(t, s.root, "v1")
	point := ports.FramingPoint{X: 0.1, Y: 0.9}
	for _, id := range []string{"a", "b", "missing"} {
		if err := s.Save(ctx, "owner", id, "v1", ports.FramingCorrection{ManualSet: true, Manual: &point}); err != nil {
			t.Fatal(err)
		}
	}
	keys := []ports.FramingKey{
		{ID: "missing", Version: "v1"},
		{ID: "e", Version: "v1"},
		{ID: "b", Version: "v2"},
		{ID: "a", Version: "v1"},
	}
	for len(keys) < 200 {
		keys = append(keys, ports.FramingKey{ID: fmt.Sprint(len(keys)), Version: "v1"})
	}
	rows, err := s.ReadBatch(ctx, "owner", keys)
	if err != nil || len(rows) != len(keys) {
		t.Fatalf("batch size %d, error %v", len(rows), err)
	}
	for i, row := range rows {
		if row.ID != keys[i].ID || row.Version != keys[i].Version {
			t.Fatalf("wrong order or version at %d", i)
		}
	}
	if rows[0].Analysis != nil || rows[0].Manual == nil || *rows[0].Manual != point ||
		rows[1].Portrait != 0 || rows[2].Manual != nil || rows[2].Portrait != 0 ||
		rows[3].Analysis == nil || rows[3].Portrait != 0.1 || rows[3].Manual == nil || *rows[3].Manual != point {
		t.Fatal("incorrect owner, version, manual point or low-score snapshot")
	}
}

func TestFramingConcurrentCorrections(t *testing.T) {
	ctx := t.Context()
	s := NewFramingIndex(t.TempDir())
	save := func(c ports.FramingCorrection) error { return s.Save(ctx, "owner", "id", "version", c) }
	ch := make(chan error, 3)
	go func() { ch <- save(ports.FramingCorrection{Topic: "snow", Label: "yes"}) }()
	go func() { ch <- save(ports.FramingCorrection{Topic: "portrait", Label: "example"}) }()
	go func() {
		ch <- save(ports.FramingCorrection{Topic: "snow", ManualSet: true, Manual: &ports.FramingPoint{X: 0, Y: 1}})
	}()
	for range 3 {
		if err := <-ch; err != nil {
			t.Fatal(err)
		}
	}
	entry, err := s.Read(ctx, "owner", "id", "version")
	if err != nil || entry.SnowLabel != "yes" || entry.PortraitLabel != "example" || entry.Manual == nil || entry.Manual.X != 0 || entry.Manual.Y != 1 {
		t.Fatalf("%v %+v", err, entry)
	}
	if err = save(ports.FramingCorrection{Topic: "portrait", ManualSet: true}); err != nil {
		t.Fatal(err)
	}
	entry, err = s.Read(ctx, "owner", "id", "version")
	if err != nil || entry.Manual != nil || entry.SnowLabel != "yes" || entry.PortraitLabel != "example" {
		t.Fatalf("%v %+v", err, entry)
	}
}

func TestPhotographyProgress(t *testing.T) {
	s := NewFramingIndex(t.TempDir())
	file := filepath.Join(s.root, "photography.json")
	if s.PhotographyProgress(t.Context()).Available {
		t.Fatal("missing snapshot")
	}
	for _, tc := range []struct {
		data  string
		valid bool
	}{
		{"{", false},
		{`{"available":true,"phase":"running","device":"nas","generatedAt":"2026-01-01T00:00:00Z","total":5,"completed":4,"deferred":2}`, false},
		{`{"available":true,"phase":"running","device":"mac","generatedAt":"2026-01-01T00:00:00Z","total":5,"completed":4,"deferred":1}`, true},
	} {
		if err := os.WriteFile(file, []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		if p := s.PhotographyProgress(t.Context()); p.Available != tc.valid {
			t.Fatalf("bad snapshot %+v", p)
		}
	}
}
