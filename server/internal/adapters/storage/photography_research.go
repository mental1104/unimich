package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

type researchReader struct {
	db     *sql.DB
	index  *FramingIndex
	packed bool
}

func (r *researchReader) Close() error { return r.db.Close() }

// 研究接口的持久库均只读附加，临时兼容表只存在内存。
func (s *FramingIndex) OpenResearch(ctx context.Context) (ports.ResearchReader, error) {
	if !filepath.IsAbs(s.root) {
		return nil, errors.New("invalid framing directory")
	}
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	fail := func(e error) (ports.ResearchReader, error) { db.Close(); return nil, e }
	for _, entry := range []struct{ name, alias string }{{"feedback.sqlite", "feedback_store"}, {"current.sqlite", "snapshot"}} {
		path := filepath.Join(s.root, entry.name)
		info, e := os.Lstat(path)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil || !info.Mode().IsRegular() {
			return fail(errors.New("invalid photography source"))
		}
		options := "mode=ro&_pragma=busy_timeout(5000)&_pragma=trusted_schema(OFF)"
		if entry.alias == "snapshot" {
			options += "&immutable=1"
		}
		if _, err = db.ExecContext(ctx, "ATTACH DATABASE ? AS "+entry.alias, framingURI(path, options)); err != nil {
			return fail(err)
		}
	}
	var photos, feedback, choices bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_list WHERE name='photos'),EXISTS(SELECT 1 FROM pragma_table_list WHERE name='feedback'),EXISTS(SELECT 1 FROM pragma_table_list WHERE name='review_choices')`).Scan(&photos, &feedback, &choices)
	if err != nil {
		return fail(err)
	}
	if !photos {
		_, err = db.ExecContext(ctx, `CREATE TEMP TABLE photos(id TEXT,owner TEXT,version TEXT,snow REAL,portrait REAL,analysis TEXT,stamp INTEGER)`)
		if err != nil {
			return fail(err)
		}
	}
	if !feedback {
		_, err = db.ExecContext(ctx, strings.Replace(feedbackSchema, "CREATE TABLE IF NOT EXISTS feedback(", "CREATE TEMP TABLE feedback(", 1))
		if err != nil {
			return fail(err)
		}
	}
	if !choices {
		_, err = db.ExecContext(ctx, `CREATE TEMP TABLE review_choices(owner TEXT,id TEXT,version TEXT,role TEXT,points TEXT)`)
		if err != nil {
			return fail(err)
		}
	}
	packed := false
	path := filepath.Join(s.root, "outline-cache-v1.sqlite")
	if info, e := os.Lstat(path); e == nil && info.Mode().IsRegular() {
		_, e = db.ExecContext(ctx, "ATTACH DATABASE ? AS packed", framingURI(path, "mode=ro&immutable=1&_pragma=trusted_schema(OFF)"))
		if e == nil {
			var n int
			packed = db.QueryRowContext(ctx, "SELECT 1 FROM packed.details LIMIT 1").Scan(&n) == nil
		}
	}
	if _, err = db.ExecContext(ctx, "BEGIN"); err != nil {
		return fail(err)
	}
	return &researchReader{db: db, index: s, packed: packed}, nil
}

func (r *researchReader) Batch(ctx context.Context, owner string, keys []ports.FramingKey) (map[string]ports.ResearchEnrichment, error) {
	return r.batch(ctx, owner, keys, false)
}
func (r *researchReader) OutlineBatch(ctx context.Context, owner string, keys []ports.FramingKey) (map[string]ports.ResearchEnrichment, error) {
	return r.batch(ctx, owner, keys, true)
}
func (r *researchReader) batch(ctx context.Context, owner string, keys []ports.FramingKey, outlines bool) (map[string]ports.ResearchEnrichment, error) {
	out := make(map[string]ports.ResearchEnrichment, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	db := r.db

	args := make([]any, 0, 3*len(keys))
	for _, k := range keys {
		args = append(args, owner, k.ID, k.Version)
	}
	cte := `WITH candidates(owner,id,version) AS (VALUES (?,?,?)` + strings.Repeat(",(?,?,?)", len(keys)-1) + `) `
	frames, err := queryFraming(ctx, db, cte+framingFields, args...)
	if err != nil {
		return nil, err
	}
	for _, f := range frames {
		out[f.ID] = ports.ResearchEnrichment{Frame: f}
	}
	var reviews bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_list WHERE schema='snapshot' AND name='reviews')`).Scan(&reviews)
	if err != nil {
		return nil, err
	}
	if !reviews {
		return out, nil
	}

	fields, join := reviewFields, ""
	if outlines {
		fields += ",r.detail"
		if r.packed {
			fields += ",CASE WHEN length(d.payload)<=30720 THEN d.payload END"
			join = " LEFT JOIN packed.details d ON d.digest=r.detail"
		}
	}
	rows, err := db.QueryContext(ctx, cte+"SELECT "+fields+" FROM candidates k JOIN snapshot.reviews r USING(owner,id,version) LEFT JOIN review_choices c USING(owner,id,version)"+join, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var digest string
		var raw []byte
		var extra []any
		if outlines {
			extra = append(extra, &digest)
			if r.packed {
				extra = append(extra, &raw)
			}
		}
		entry, e := scanReviewExtra(rows, extra...)
		if e != nil {
			return nil, e
		}
		if entry.ID != "" {
			if outlines && entry.Choice == nil && (len(entry.Review.Picks) > 0 || hasPersonCandidate(entry.Review)) {
				var full ports.PhotoReview
				if len(raw) == 0 || decodeReview(raw, digest, &full) != nil {
					full = ports.PhotoReview{}
					e = r.index.loadReview(digest, &full)
					if e != nil && !errors.Is(e, ports.ErrNotFound) {
						return nil, e
					}
				}
				if e == nil && reflect.DeepEqual(entry.Review, full.Summary()) {
					entry.Review = full
				}
			}
			v := out[entry.ID]
			v.Review = &entry
			out[entry.ID] = v
		}
	}
	return out, rows.Err()
}

func hasPersonCandidate(r ports.PhotoReview) bool {
	for _, o := range r.Objects {
		if o.ClassID == 0 && o.Score >= .5 {
			return true
		}
	}
	return false
}

const preferenceSchema = `CREATE TABLE IF NOT EXISTS main.blind_preferences(
 owner TEXT NOT NULL,a TEXT NOT NULL,av TEXT NOT NULL,b TEXT NOT NULL,bv TEXT NOT NULL,winner TEXT NOT NULL,updated INTEGER NOT NULL,
 PRIMARY KEY(owner,a,av,b,bv)) WITHOUT ROWID`

func (s *FramingIndex) SavePreference(ctx context.Context, owner string, p ports.BlindPreference) error {
	db, err := s.open(ctx, true)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err = db.ExecContext(ctx, preferenceSchema); err != nil {
		return err
	}
	if p.A.ID > p.B.ID {
		p.A, p.B = p.B, p.A
	}
	if p.Winner == "" {
		_, err = db.ExecContext(ctx, `DELETE FROM main.blind_preferences WHERE owner=? AND a=? AND av=? AND b=? AND bv=?`, owner, p.A.ID, p.A.Version, p.B.ID, p.B.Version)
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO main.blind_preferences VALUES(?,?,?,?,?,?,unixepoch()) ON CONFLICT(owner,a,av,b,bv) DO UPDATE SET winner=excluded.winner,updated=excluded.updated`, owner, p.A.ID, p.A.Version, p.B.ID, p.B.Version, p.Winner)
	return err
}
func (s *FramingIndex) ResearchScene(ctx context.Context, owner, id, version string) ([]ports.ReviewEntry, error) {
	db, err := s.openReviews(ctx, false)
	if errors.Is(err, ports.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT `+reviewFields+` FROM snapshot.reviews r LEFT JOIN review_choices c USING(owner,id,version)
 WHERE r.owner=? AND r.scene<>'' AND r.scene=(SELECT scene FROM snapshot.reviews WHERE owner=? AND id=? AND version=?) ORDER BY r.stamp,r.id LIMIT 101`, owner, owner, id, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ports.ReviewEntry{}
	for rows.Next() {
		r, e := scanReview(rows, nil)
		if e != nil {
			return nil, e
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// 检测原子换版或人工反馈写入，统计期间变化则由应用层拒绝结果。
func (s *FramingIndex) ResearchRevision() string {
	result := ""
	for _, name := range []string{"current.sqlite", "feedback.sqlite", "feedback.sqlite-wal"} {
		info, err := os.Stat(filepath.Join(s.root, name))
		if err == nil {
			result += fmt.Sprintf("%s:%d:%d;", name, info.Size(), info.ModTime().UnixNano())
		}
	}
	return result
}
