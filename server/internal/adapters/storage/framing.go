package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/mental1104/immich/server/internal/ports"
	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
)

type FramingIndex struct{ root string }

func NewFramingIndex(root string) *FramingIndex {
	if root == "" {
		root = "/photo-edit-workbench/.framing"
	}
	return &FramingIndex{root: root}
}

const feedbackSchema = `CREATE TABLE IF NOT EXISTS feedback(
 owner TEXT NOT NULL,id TEXT NOT NULL,version TEXT NOT NULL,
 snowLabel TEXT,portraitLabel TEXT,x REAL,y REAL,updated INTEGER NOT NULL,
 PRIMARY KEY(owner,id,version)) WITHOUT ROWID`

func framingURI(path, options string) string {
	u := url.URL{Scheme: "file", Path: path, RawQuery: options}
	return u.String()
}

// 每次读取重新打开只读快照，原子替换不会影响正在使用旧文件的请求。
// 首次发布前用空表保留单张纠错。读取不创建持久文件，写入只连接反馈库。
func (s *FramingIndex) open(ctx context.Context, write bool) (*sql.DB, error) {
	if !filepath.IsAbs(s.root) {
		return nil, errors.New("invalid framing directory")
	}
	path := filepath.Join(s.root, "feedback.sqlite")
	source := framingURI(path, "mode=rw&_pragma=busy_timeout(5000)&_pragma=trusted_schema(OFF)")
	if write {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err == nil {
			if err = file.Close(); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	if info, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) && !write {
		source = ":memory:"
	} else if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("invalid feedback file")
	}
	db, err := sql.Open("sqlite3", source)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, feedbackSchema); err != nil {
		db.Close()
		return nil, err
	}
	if write {
		return db, nil
	}
	path = filepath.Join(s.root, "current.sqlite")
	if info, e := os.Lstat(path); errors.Is(e, os.ErrNotExist) {
		_, err = db.ExecContext(ctx, `CREATE TEMP TABLE photos(id TEXT,owner TEXT,version TEXT,snow REAL,portrait REAL,analysis TEXT,stamp INTEGER)`)
	} else if e != nil || !info.Mode().IsRegular() {
		err = errors.New("invalid framing snapshot")
	} else {
		_, err = db.ExecContext(ctx, "ATTACH DATABASE ? AS snapshot", framingURI(path, "mode=ro&immutable=1"))
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// 只读取契约字段，过大或格式异常的分析不返回，仍可人工标注。
func scanFraming(r interface{ Scan(...any) error }) (ports.FramingEntry, error) {
	var out ports.FramingEntry
	var raw string
	var x, y sql.NullFloat64
	err := r.Scan(&out.ID, &out.Version, &out.Snow, &out.Portrait, &raw, &out.SnowLabel, &out.PortraitLabel, &x, &y)
	if err != nil {
		return out, err
	}
	if x.Valid && y.Valid {
		out.Manual = &ports.FramingPoint{X: x.Float64, Y: y.Float64}
	}
	if raw != "" {
		var a ports.FramingAnalysis
		if json.Unmarshal([]byte(raw), &a) == nil && a.Width > 0 && a.Height > 0 && a.Points != nil && len(a.Points) <= 24 {
			out.Analysis = &a
		}
	}
	return out, nil
}

const framingFields = `SELECT c.id,c.version,coalesce(p.snow,0),coalesce(p.portrait,0),
 CASE WHEN length(p.analysis)<=32768 THEN p.analysis ELSE '' END,
 coalesce(f.snowLabel,''),coalesce(f.portraitLabel,''),f.x,f.y
 FROM candidates c LEFT JOIN photos p USING(owner,id,version) LEFT JOIN feedback f USING(owner,id,version)`

func (s *FramingIndex) Read(ctx context.Context, owner, id, version string) (ports.FramingEntry, error) {
	db, err := s.open(ctx, false)
	if err != nil {
		return ports.FramingEntry{}, err
	}
	defer db.Close()
	return scanFraming(db.QueryRowContext(ctx, `WITH candidates(owner,id,version) AS (VALUES(?,?,?)) `+framingFields, owner, id, version))
}

// 批量点位和手工标记在同一份快照里读取。占位符之外不拼接任何输入。
func (s *FramingIndex) ReadBatch(ctx context.Context, owner string, keys []ports.FramingKey) ([]ports.FramingEntry, error) {
	if len(keys) == 0 {
		return []ports.FramingEntry{}, nil
	}
	db, err := s.open(ctx, false)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	args := make([]any, 0, 4*len(keys))
	for i, key := range keys {
		args = append(args, owner, key.ID, key.Version, i)
	}
	query := `WITH candidates(owner,id,version,ordinal) AS (VALUES (?,?,?,?)` +
		strings.Repeat(",(?,?,?,?)", len(keys)-1) + ") " + framingFields + " ORDER BY c.ordinal"
	return queryFraming(ctx, db, query, args...)
}

func (s *FramingIndex) Candidates(ctx context.Context, owner string, q ports.FramingQuery, take int) ([]ports.FramingEntry, error) {
	db, err := s.open(ctx, false)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	// 列名仅取白名单常量。人工确认和范例允许低分、未入索引的照片进入专题。
	score, label := "p.snow", "f.snowLabel"
	if q.Topic == "portrait" {
		score, label = "p.portrait", "f.portraitLabel"
	}
	auto := score + ">=0.65"
	if q.Mode == "all" {
		auto = score + ">=0.35"
	}
	auto += " AND (" + label + " IS NULL OR " + label + "='unsure')"
	manual := label + " IN ('yes','example')"
	if q.Mode == "review" {
		auto = score + ">=0.35 AND " + score + "<0.65 AND " + label + " IS NULL"
		manual = "0"
	}
	// 先按复合索引从自动候选中取一页，避免排序整批分析数据。
	// offset 先消耗人工项，剩余偏移交给自动候选。两段在同一 SQLite 读快照内完成。
	query := `WITH chosen AS MATERIALIZED (
 SELECT f.owner,f.id,f.version,CASE WHEN ` + label + `='example' THEN 0 ELSE 1 END AS priority,
 0 AS score,f.updated AS stamp FROM feedback f WHERE f.owner=?1 AND ` + manual + `
 ), ranked AS MATERIALIZED (
 SELECT p.owner,p.id,p.version,2 AS priority,` + score + ` AS score,p.stamp
 FROM photos p LEFT JOIN feedback f USING(owner,id,version)
 WHERE p.owner=?1 AND ` + auto + `
 ORDER BY ` + score + ` DESC,p.stamp DESC,p.id
 LIMIT ?2 OFFSET max(0,?3-(SELECT count(*) FROM chosen))
 ), candidates AS (
 SELECT * FROM chosen UNION ALL SELECT * FROM ranked
 ORDER BY priority,score DESC,stamp DESC,id,version
 LIMIT ?2 OFFSET min(?3,(SELECT count(*) FROM chosen)))
 ` + framingFields + ` ORDER BY c.priority,c.score DESC,c.stamp DESC,c.id,c.version`
	return queryFraming(ctx, db, query, owner, take, q.Offset)
}

func queryFraming(ctx context.Context, db *sql.DB, query string, args ...any) ([]ports.FramingEntry, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ports.FramingEntry
	for rows.Next() {
		entry, err := scanFraming(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

func (s *FramingIndex) Save(ctx context.Context, owner, id, version string, c ports.FramingCorrection) error {
	db, err := s.open(ctx, true)
	if err != nil {
		return err
	}
	defer db.Close()
	var snow, portrait, x, y any
	if c.Label != "" && c.Label != "reset" {
		if c.Topic == "snow" {
			snow = c.Label
		} else {
			portrait = c.Label
		}
	}
	if c.Manual != nil {
		x, y = c.Manual.X, c.Manual.Y
	}
	// 一条原子 UPSERT 仅替换声明修改的字段，避免两个标签或人工点交叉覆盖。
	_, err = db.ExecContext(ctx, `INSERT INTO feedback(owner,id,version,snowLabel,portraitLabel,x,y,updated)
 VALUES(?,?,?,?,?,?,?,unixepoch()) ON CONFLICT(owner,id,version) DO UPDATE SET
 snowLabel=CASE WHEN ? THEN excluded.snowLabel ELSE feedback.snowLabel END,
 portraitLabel=CASE WHEN ? THEN excluded.portraitLabel ELSE feedback.portraitLabel END,
 x=CASE WHEN ? THEN excluded.x ELSE feedback.x END,
 y=CASE WHEN ? THEN excluded.y ELSE feedback.y END,updated=excluded.updated`,
		owner, id, version, snow, portrait, x, y, c.Topic == "snow" && c.Label != "", c.Topic == "portrait" && c.Label != "", c.ManualSet, c.ManualSet)
	return err
}

func (s *FramingIndex) PhotographyProgress(ctx context.Context) ports.PhotographyProgress {
	var p, missing ports.PhotographyProgress
	file := filepath.Join(s.root, "photography.json")
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2048 || ctx.Err() != nil {
		return missing
	}
	data, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(data, &p) != nil || !p.Valid() {
		return missing
	}
	return p
}
