package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/ports"
	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
)

const schema = `CREATE TABLE catalog(owner TEXT NOT NULL);
CREATE TABLE photos(
 id TEXT PRIMARY KEY,owner TEXT NOT NULL,version TEXT NOT NULL,snow REAL NOT NULL,
 portrait REAL NOT NULL,analysis TEXT NOT NULL,stamp INTEGER NOT NULL)`
const indexes = `CREATE INDEX snow_order ON photos(owner,snow DESC,stamp DESC,id,version);
CREATE INDEX portrait_order ON photos(owner,portrait DESC,stamp DESC,id,version)`

// 在精选内部优先展示检测到相应主体的照片，保持校准后的分档。
func ordered(score, evidence float64) float64 {
	if score < .65 {
		return score
	}
	return .65 + (score-.65)*(.68+.32*evidence)
}
func project(a *asset) (float64, float64, string, error) {
	if !uuid.MatchString(a.ID) || len(a.Version) != 32 || math.IsNaN(a.Snow+a.Portrait) || min(a.Snow, a.Portrait) < 0 || max(a.Snow, a.Portrait) > 1 {
		return 0, 0, "", errors.New("invalid snapshot record")
	}
	var snow, portrait float64
	raw := a.Analysis
	if raw != "" {
		var r ports.FramingAnalysis
		if _, ok := readResult([]byte(raw)); !ok || len(raw) > 32768 || json.Unmarshal([]byte(raw), &r) != nil {
			return 0, 0, "", errors.New("invalid analysis")
		}
		points := r.Points[:0]
		for _, p := range r.Points {
			switch p.Kind {
			case "peak":
				if a.Snow < .35 && !a.snowConfirmed {
					continue
				}
				snow = max(snow, p.Confidence)
			case "face", "eye":
				portrait = max(portrait, p.Confidence)
			case "person":
				portrait = max(portrait, p.Confidence*.82)
			}
			points = append(points, p)
		}
		if len(points) != len(r.Points) {
			r.Points = points
			b, err := json.Marshal(r)
			if err != nil {
				return 0, 0, "", err
			}
			raw = string(b)
		}
	}
	return ordered(a.Snow, snow), ordered(a.Portrait, portrait), raw, nil
}

func build(ctx context.Context, path string, st state, ids []string) error {
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, schema+";"+reviewSchema); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 筛选结果可能为空，下一次发布仍需核验快照归属。
	if _, err = tx.ExecContext(ctx, "INSERT INTO catalog VALUES(?)", st.Owner); err != nil {
		return err
	}
	insert, err := tx.PrepareContext(ctx, "INSERT INTO photos VALUES(?,?,?,?,?,?,?)")
	if err != nil {
		return err
	}
	defer insert.Close()
	scenes := groupScenes(st.Rows)
	reviews, err := tx.PrepareContext(ctx, "INSERT INTO reviews VALUES(?,?,?,?,?,?,?,?,?)")
	if err != nil {
		return err
	}
	defer reviews.Close()
	for _, id := range ids {
		a := st.Rows[id]
		if r := a.Review; r != nil {
			if _, e := reviews.ExecContext(ctx, id, st.Owner, a.Version, a.Stamp, r.Role, r.Light, scenes[id], r.Summary, r.Detail); e != nil {
				return e
			}
		}
		snow, portrait, raw, e := project(a)
		if e != nil {
			return e
		}
		if _, e = insert.ExecContext(ctx, id, st.Owner, a.Version, snow, portrait, raw, a.Stamp); e != nil {
			return e
		}
	}
	if _, err = tx.ExecContext(ctx, indexes+";"+reviewIndexes); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	var ok string
	if err = db.QueryRowContext(ctx, "pragma quick_check").Scan(&ok); err != nil {
		return err
	}
	if ok != "ok" {
		return errors.New("invalid database")
	}
	return db.Close()
}

func push(ctx context.Context, path, owner string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, f); err != nil {
		return "", err
	}
	sum := hex.EncodeToString(hash.Sum(nil))
	if _, err = f.Seek(0, 0); err != nil {
		return "", err
	}
	// 上传、校验和切换在同一文件系统。旧读者继续使用已打开的快照，反馈库永不覆盖。
	cmd := remote(ctx, `set -eu
umask 077
mkdir -p `+root+`
cd `+root+`
test ! -L current.sqlite
test ! -L feedback.sqlite
# NAS 登录用户持有反馈文件，即使 API 以不同 UID 运行，后台仍能只读学习。
if test ! -e feedback.sqlite; then (set -C; : > feedback.sqlite); fi
test -f feedback.sqlite
if test -f current.sqlite; then
 previous=$(sqlite3 -readonly current.sqlite 'select owner from photos limit 1')
 if test -z "$previous"; then previous=$(sqlite3 -readonly current.sqlite 'select owner from catalog'); fi
 test "$previous" = '`+owner+`'
fi
temp=$(mktemp .upload.XXXXXXXX)
trap 'rm -f "$temp" "$temp.previous"' EXIT
cat >"$temp"
test "$(sha256sum "$temp" |cut -d' ' -f1)" = "`+sum+`"
test "$(sqlite3 -readonly "$temp" 'pragma quick_check')" = ok
if test -f current.sqlite; then
 ln current.sqlite "$temp.previous"
 mv -f "$temp.previous" previous.sqlite
fi
mv -f "$temp" current.sqlite`)
	cmd.Stdin = f
	if err = cmd.Run(); err != nil {
		return "", fmt.Errorf("publish: %w", err)
	}
	return sum, nil
}

func snapshot(ctx context.Context, st state, keep, publish bool) error {
	if st.Rows == nil || (!photoMode && len(st.Rows) == 0) || !uuid.MatchString(st.Owner) {
		return errors.New("invalid snapshot")
	}
	start := time.Now()
	ids := keys(st.Rows)
	hash := sha256.New()
	fmt.Fprintf(hash, "v2 %s\n", st.Owner)
	analyzed, exhausted := 0, 0
	for _, id := range ids {
		a := st.Rows[id]
		if a.ID != id {
			return errors.New("snapshot ID mismatch")
		}
		if a.Analysis != "" {
			analyzed++
		}
		if a.Attempts >= 3 {
			exhausted++
		}
		if r := a.Review; r != nil {
			fmt.Fprintln(hash, r.Detail, r.Signature, r.Aspect)
		}
		fmt.Fprintln(hash, id, a.Version, a.Snow, a.Portrait, a.snowConfirmed, a.Stamp, a.Analysis)
	}
	rev := hex.EncodeToString(hash.Sum(nil))
	fmt.Printf("snapshot rows=%d analyzed=%d exhausted=%d\n", len(ids), analyzed, exhausted)
	if publish && !keep {
		cached, _ := os.ReadFile("published")
		pair := strings.Fields(string(cached))
		if len(pair) == 2 && pair[0] == rev {
			actual, e := remote(ctx, "sha256sum "+root+"/current.sqlite").Output()
			if e == nil && strings.HasPrefix(string(actual), pair[1]+" ") {
				fmt.Println("snapshot unchanged")
				return nil
			}
		}
	}
	temp, err := os.CreateTemp(".", "snapshot-*.sqlite")
	if err != nil {
		return err
	}
	path := temp.Name()
	defer os.Remove(path)
	if err = temp.Close(); err != nil {
		return err
	}
	if err = build(ctx, path, st, ids); err != nil {
		return err
	}
	if publish {
		sum, e := push(ctx, path, st.Owner)
		if e != nil {
			return e
		}
		if e = os.WriteFile("published", []byte(rev+" "+sum+"\n"), 0600); e != nil {
			return e
		}
		fmt.Printf("published sha256=%s elapsed=%s\n", sum, time.Since(start))
	}
	if keep {
		return os.Rename(path, "snapshot.sqlite")
	}
	return nil
}
