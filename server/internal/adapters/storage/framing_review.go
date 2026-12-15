package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"

	"github.com/mental1104/immich/server/internal/ports"
)

const reviewChoiceSchema = `CREATE TABLE IF NOT EXISTS main.review_choices(
 owner TEXT NOT NULL,id TEXT NOT NULL,version TEXT NOT NULL,
 role TEXT NOT NULL,points TEXT NOT NULL,
 PRIMARY KEY(owner,id,version)) WITHOUT ROWID`

// 旧快照没有 reviews。读取旧反馈库时仅建空临时表，用户首次修改才持久化。
func (s *FramingIndex) openReviews(ctx context.Context, write bool) (*sql.DB, error) {
	db, err := s.open(ctx, write)
	if err != nil {
		return nil, err
	}
	if write {
		_, err = db.ExecContext(ctx, reviewChoiceSchema)
	} else {
		var reviews, choices bool
		err = db.QueryRowContext(ctx, `SELECT
 EXISTS(SELECT 1 FROM pragma_table_list WHERE schema='snapshot' AND name='reviews' AND type='table'),
 EXISTS(SELECT 1 FROM main.sqlite_master WHERE type='table' AND name='review_choices')`).Scan(&reviews, &choices)
		if err == nil && !reviews {
			err = ports.ErrNotFound
		}
		if err == nil && !choices {
			_, err = db.ExecContext(ctx, `CREATE TEMP TABLE review_choices(owner TEXT,id TEXT,version TEXT,role TEXT,points TEXT,PRIMARY KEY(owner,id,version))`)
		}
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

var reviewScene = regexp.MustCompile(`^[a-zA-Z0-9_-]{0,128}$`)
var reviewDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

const reviewFields = `r.id,r.version,r.scene,r.role,r.light,
 CASE WHEN length(r.summary)<=30720 THEN r.summary ELSE '' END,
 coalesce(c.role,''),coalesce(c.points,'')`

// 坏行仍占一个快照位次，批量可见性检查会过滤无 ID 的占位项。
func scanReview(row interface{ Scan(...any) error }, digest *string) (ports.ReviewEntry, error) {
	if digest != nil {
		return scanReviewExtra(row, digest)
	}
	return scanReviewExtra(row)
}
func scanReviewExtra(row interface{ Scan(...any) error }, extra ...any) (ports.ReviewEntry, error) {
	var e ports.ReviewEntry
	var role, light, raw, choice, points string
	targets := []any{&e.ID, &e.Version, &e.Scene, &role, &light, &raw, &choice, &points}
	targets = append(targets, extra...)
	if err := row.Scan(targets...); err != nil {
		return ports.ReviewEntry{}, err
	}
	if !reviewScene.MatchString(e.Scene) || len(raw) > ports.PhotoReviewMaxBytes || json.Unmarshal([]byte(raw), &e.Review) != nil ||
		e.Review.Role != role || e.Review.Light != light || !ports.ValidatePhotoReview(&e.Review, false) {
		return ports.ReviewEntry{}, nil
	}
	if choice != "" {
		c := &ports.ReviewChoice{Role: choice}
		if len(points) > 4096 || json.Unmarshal([]byte(points), &c.Points) != nil || !c.Valid() {
			return ports.ReviewEntry{}, nil
		}
		e.Choice = c
	}
	return e, nil
}

func (s *FramingIndex) ReviewCandidates(ctx context.Context, owner string, q ports.ReviewQuery, take int) ([]ports.ReviewEntry, error) {
	db, err := s.openReviews(ctx, false)
	if errors.Is(err, ports.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer db.Close()
	// 先按轻量复合索引分页。人工选择使用单独分支，避免 COALESCE 使自动角色索引失效。
	args := []any{owner, take, q.Offset}
	from := `SELECT r.id,r.stamp FROM snapshot.reviews r WHERE r.owner=?1`
	order, resultOrder := `stamp DESC,id`, `r.stamp DESC,r.id`
	switch {
	case ports.ReviewRole(q.Filter):
		args = append(args, q.Filter)
		from += ` AND r.role=?4 AND NOT EXISTS (
 SELECT 1 FROM review_choices c WHERE c.owner=r.owner AND c.id=r.id AND c.version=r.version)
 UNION ALL SELECT r.id,r.stamp FROM review_choices c
 CROSS JOIN snapshot.reviews r USING(owner,id,version) WHERE c.owner=?1 AND c.role=?4`
	case ports.ReviewLight(q.Filter):
		args = append(args, q.Filter)
		from += ` AND r.light=?4`
	case q.Filter == "scenes":
		from = `SELECT r.id,r.stamp,r.scene FROM snapshot.reviews r WHERE r.owner=?1 AND r.scene<>''`
		order, resultOrder = `scene DESC,`+order, `r.scene DESC,`+resultOrder
	}
	query := `WITH ranked AS MATERIALIZED (` + from + ` ORDER BY ` + order + ` LIMIT ?2 OFFSET ?3)
 SELECT ` + reviewFields + ` FROM ranked CROSS JOIN snapshot.reviews r ON r.id=ranked.id
 LEFT JOIN review_choices c ON c.owner=r.owner AND c.id=r.id AND c.version=r.version
 WHERE r.owner=?1 ORDER BY ` + resultOrder
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []ports.ReviewEntry
	for rows.Next() {
		e, err := scanReview(rows, nil)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func (s *FramingIndex) ReadReview(ctx context.Context, owner, id, version string) (ports.ReviewEntry, error) {
	var zero ports.ReviewEntry
	db, err := s.openReviews(ctx, false)
	if err != nil {
		return zero, err
	}
	defer db.Close()
	var digest string
	entry, err := scanReview(db.QueryRowContext(ctx, `SELECT `+reviewFields+`,r.detail
 FROM snapshot.reviews r LEFT JOIN review_choices c USING(owner,id,version)
 WHERE r.owner=? AND r.id=? AND r.version=?`, owner, id, version), &digest)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && entry.ID == "") {
		return zero, ports.ErrNotFound
	}
	if err != nil {
		return zero, err
	}
	var detail ports.PhotoReview
	if err = s.loadReview(digest, &detail); err != nil {
		return zero, err
	}
	if !reflect.DeepEqual(entry.Review, detail.Summary()) {
		return zero, ports.ErrNotFound
	}
	entry.Review = detail
	return entry, nil
}

// 详情只接受内容摘要，不解析来自请求或快照的路径。根目录句柄阻止链接越界。
func (s *FramingIndex) loadReview(digest string, dst *ports.PhotoReview) error {
	if !reviewDigest.MatchString(digest) {
		return ports.ErrNotFound
	}
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return err
	}
	defer root.Close()
	path := filepath.Join("reviews", digest[:2], digest+".json")
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > ports.PhotoReviewMaxBytes {
		return ports.ErrNotFound
	}
	file, err := root.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return ports.ErrNotFound
	}
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, ports.PhotoReviewMaxBytes+1))
	if err != nil {
		return err
	}
	return decodeReview(data, digest, dst)
}
func decodeReview(data []byte, digest string, dst *ports.PhotoReview) error {
	sum := sha256.Sum256(data)
	if len(data) > ports.PhotoReviewMaxBytes || hex.EncodeToString(sum[:]) != digest ||
		json.Unmarshal(data, dst) != nil || !ports.ValidatePhotoReview(dst, true) {
		return ports.ErrNotFound
	}
	return nil
}

func (s *FramingIndex) SaveChoice(ctx context.Context, owner, id, version string, choice *ports.ReviewChoice) error {
	db, err := s.openReviews(ctx, true)
	if err != nil {
		return err
	}
	defer db.Close()
	if choice == nil {
		_, err = db.ExecContext(ctx, `DELETE FROM main.review_choices WHERE owner=? AND id=? AND version=?`, owner, id, version)
		return err
	}
	points, err := json.Marshal(choice.Points)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO main.review_choices(owner,id,version,role,points) VALUES(?,?,?,?,?)
 ON CONFLICT(owner,id,version) DO UPDATE SET role=excluded.role,points=excluded.points`,
		owner, id, version, choice.Role, string(points))
	return err
}
