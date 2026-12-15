package storage

import (
	"database/sql"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"path/filepath"
	"testing"
)

func TestResearchReaderUsesVersionsAndOwner(t *testing.T) {
	root := t.TempDir()
	publishReview(t, root, "v1")
	s := NewFramingIndex(root)
	reader, e := s.OpenResearch(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	defer reader.Close()
	out, e := reader.Batch(t.Context(), "owner", []ports.FramingKey{{ID: "a", Version: "v1"}, {ID: "e", Version: "v1"}, {ID: "b", Version: "old"}})
	if e != nil {
		t.Fatal(e)
	}
	if out["a"].Review == nil || out["e"].Review != nil || out["b"].Review != nil {
		t.Fatal("owner/version leak", out)
	}
	out, e = reader.Batch(t.Context(), "owner", []ports.FramingKey{{ID: "c", Version: "v1"}})
	if e != nil || out["c"].Review == nil {
		t.Fatal("reader reuse failed", e)
	}
}
func TestBlindPreferencesSurviveReopenAndUndo(t *testing.T) {
	root := t.TempDir()
	s := NewFramingIndex(root)
	p := ports.BlindPreference{A: ports.FramingKey{ID: "b", Version: "v1"}, B: ports.FramingKey{ID: "a", Version: "v2"}, Winner: "a"}
	if e := s.SavePreference(t.Context(), "owner", p); e != nil {
		t.Fatal(e)
	}
	db, e := sql.Open("sqlite3", filepath.Join(root, "feedback.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var n int
	count := func(want int) {
		t.Helper()
		if e := db.QueryRow(`SELECT count(*) FROM blind_preferences WHERE owner='owner' AND a='a' AND av='v2' AND b='b' AND bv='v1' AND winner='a'`).Scan(&n); e != nil || n != want {
			t.Fatalf("saved=%d want=%d err=%v", n, want, e)
		}
	}
	count(1)
	p.A, p.B = p.B, p.A
	p.Winner = ""
	if e = NewFramingIndex(root).SavePreference(t.Context(), "other", p); e != nil {
		t.Fatal(e)
	}
	count(1)
	if e = NewFramingIndex(root).SavePreference(t.Context(), "owner", p); e != nil {
		t.Fatal(e)
	}
	count(0)
}

func TestResearchDoesNotCreatePersistentFiles(t *testing.T) {
	root := t.TempDir()
	s := NewFramingIndex(root)
	reader, err := s.OpenResearch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = reader.Batch(t.Context(), "owner", []ports.FramingKey{{ID: "a", Version: "v1"}}); err != nil {
		t.Fatal(err)
	}
	reader.Close()
	files, err := os.ReadDir(root)
	if err != nil || len(files) != 0 {
		t.Fatal("read-only statistics created persistent state", files, err)
	}
}

func TestOutlineBatch(t *testing.T) {
	root := t.TempDir()
	path := publishReview(t, root, "v1")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := NewFramingIndex(root)
	read := func() {
		reader, err := s.OpenResearch(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		got, err := reader.(*researchReader).OutlineBatch(t.Context(), "owner", []ports.FramingKey{{ID: "a", Version: "v1"}, {ID: "e", Version: "v1"}, {ID: "b", Version: "old"}})
		if err != nil || got["a"].Review == nil || len(got["a"].Review.Review.Objects[0].Outline) != 3 || got["e"].Review != nil || got["b"].Review != nil {
			t.Fatal(got, err)
		}
	}
	read()
	db, err := sql.Open("sqlite3", filepath.Join(root, "outline-cache-v1.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE details(digest TEXT PRIMARY KEY,payload BLOB)"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO details VALUES(?,?)", filepath.Base(path)[:64], data); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	read()
}

func TestPortraitInputs(t *testing.T) {
	root := t.TempDir()
	publishReview(t, root, "v1")
	db, err := sql.Open("sqlite3", filepath.Join(root, "current.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT OR REPLACE INTO photos VALUES('a','owner','v1',0,.4,'{}',0),('skip','owner','v1',0,.1,'{}',0),('fallback','owner','v1',0,.1,'{}',0);
 INSERT INTO reviews(id,owner,version,summary,detail,scene) VALUES('fallback','owner','v1','{"objects":[{"classId":0,"score":0.8}]}','test','')`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	s := NewFramingIndex(root)
	reader, err := s.OpenResearch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	data, err := reader.(ports.PortraitInputs).PortraitSources(t.Context())
	if err != nil || data["owner"]["a"].Digest == "" || data["owner"]["fallback"].Digest == "" || data["owner"]["skip"].ID != "" {
		t.Fatal(err, data)
	}
	if err := s.PublishPortraits(&ports.PortraitSnapshot{Revision: "v", Owners: data}); err != nil {
		t.Fatal(err)
	}
	next, err := s.LoadPortraits()
	if err != nil || next.Revision != "v" || next.Owners["owner"]["a"].Version != "v1" {
		t.Fatal(err)
	}
}
