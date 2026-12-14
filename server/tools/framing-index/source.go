// Command framing-index runs a private photography DAG outside the API and upload workers.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
)

const (
	root  = "/volume1/docker/immich/photo-edit-workbench/.framing"
	model = "nllb-clip-base-siglip__v1"
	dim   = 768
	psql  = `/usr/local/bin/docker exec -i postgresql sh -c 'psql -XqAt -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d immich'`
)

var uuid = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
var safeThumb = regexp.MustCompile(`^[a-f0-9-]{36}/[a-f0-9]{2}/[a-f0-9]{2}/[a-f0-9-]{36}_preview(_edited)?\.jpeg$`)

func remote(ctx context.Context, command string) *exec.Cmd {
	if localNAS {
		return exec.CommandContext(ctx, "/bin/sh", "-c", command)
	}
	return exec.CommandContext(ctx, "/usr/bin/ssh", "-oBatchMode=yes", "-oConnectTimeout=10", "-oServerAliveInterval=15", "-oServerAliveCountMax=3", "nas", command)
}
func stream(parent context.Context, q string, fn func([]string) error) error {
	ctx, cancel := context.WithTimeout(parent, 8*time.Minute)
	defer cancel()
	cmd := remote(ctx, psql)
	cmd.Stdin = strings.NewReader("BEGIN READ ONLY; SET LOCAL statement_timeout='180s'; COPY (" + q + ") TO STDOUT; ROLLBACK;\n")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	s := bufio.NewScanner(out)
	for s.Scan() {
		if err = fn(strings.Split(s.Text(), "\t")); err != nil {
			cancel()
			cmd.Wait()
			return err
		}
	}
	if s.Err() != nil {
		cancel()
		cmd.Wait()
		return s.Err()
	}
	return cmd.Wait()
}

type asset struct {
	ID, Version, Revision      string
	Stamp                      int64
	Face                       float64
	SeedSnow, SeedPortrait     bool
	Scores                     [4]float64
	Snow, Portrait             float64
	Analysis                   string
	Review                     *reviewRecord
	PhotoKey, PhotoAttemptKey  string
	faces                      string
	RidgeRevision              int
	BodyRevision, BodyAttempts int
	BodyNext                   int64
	portraitConfirmed          bool
	portraitRejected           bool
	Attempts                   int
	Next                       int64
	Priority                   bool
	snowConfirmed              bool
	manual                     *[2]float64
	path                       string
}
type state struct {
	Owner, Revision string
	Rows            map[string]*asset
}

func digest(s string) string { d := sha256.Sum256([]byte(s)); return hex.EncodeToString(d[:]) }
func catalog(ctx context.Context, owner string) (map[string]*asset, error) {
	if !uuid.MatchString(owner) {
		return nil, errors.New("owner UUID required")
	}
	actual := ""
	err := stream(ctx, `select value::jsonb#>>'{machineLearning,clip,modelName}' from system_metadata where key='system-config'`, func(f []string) error { actual = f[0]; return nil })
	if err != nil {
		return nil, err
	}
	if actual != model {
		return nil, errors.New("incompatible CLIP model")
	}
	// 仅拉取当前账号可见的照片及其展示版预览。文件路径只用于本轮内存内的读取。
	q := `WITH faces as (SELECT "assetId",max(("boundingBoxX2"-"boundingBoxX1")::float / nullif("imageWidth",0)*("boundingBoxY2"-"boundingBoxY1")/nullif("imageHeight",0)) as fraction,
 string_agg(concat_ws(',',"imageWidth","imageHeight","boundingBoxX1","boundingBoxY1","boundingBoxX2","boundingBoxY2"),';' ORDER BY id) filter(where "sourceType"='machine-learning' and not exists (select 1 from person p where p."personGroupId"=af."personGroupId" and p."ownerId"=af."ownerId" and p."isHidden")) AS boxes
 FROM asset_face af WHERE "deletedAt" is null and "isVisible" and "ownerId"='` + owner + `' group by 1),
 seeds as (select m."assetId",bool_or(b."albumName"='山川与雪山') snow,bool_or(b."albumName"='人像照片') portrait from album b
 join album_user au on au."albumId"=b.id AND au.role='owner' AND au."userId"='` + owner + `'
 join album_asset m on m."albumId"=b.id where b."deletedAt" is null and b."albumName" in ('山川与雪山','人像照片') and b.description like '2026-11-22%快照不会自动更新。' group by 1)
 SELECT a.id,md5(encode(a.checksum,'hex')||':'||a."isEdited"::text||':'||f."updateId"::text),extract(epoch from a."fileCreatedAt")::bigint,
 substring(f.path from 14),coalesce(faces.fraction,0),coalesce(s.xmin::text,''),coalesce(seeds.snow,false),coalesce(seeds.portrait,false),coalesce(ex."fNumber"::text,''),coalesce(btrim(ex."exposureTime", E' \t\n\r'),''),coalesce(faces.boxes,'')
 FROM asset a LEFT JOIN smart_search s ON s."assetId"=a.id JOIN asset_file f ON f."assetId"=a.id AND f.type='preview' AND f."isEdited"=a."isEdited"
 LEFT JOIN asset_exif ex on ex."assetId"=a.id LEFT JOIN faces on faces."assetId"=a.id LEFT JOIN seeds on seeds."assetId"=a.id
 WHERE a."ownerId"='` + owner + `' AND a.type='IMAGE' AND a.visibility='timeline' AND a.status='active' AND a."deletedAt" IS NULL AND NOT a."isOffline" AND f.path LIKE '/data/thumbs/%'`
	rows := map[string]*asset{}
	seen := false
	err = stream(ctx, q, func(f []string) error {
		seen = true
		return addCapture(rows, owner, f)
	})
	if err == nil && !seen {
		return nil, errors.New("empty catalog, retaining previous snapshot")
	}
	return rows, err
}

// 先筛选再合并检查点，防止截图从旧结果、人工反馈或重试队列重新进入分析。
func addCapture(rows map[string]*asset, owner string, f []string) error {
	if len(f) != 11 {
		return errors.New("invalid catalog row")
	}
	if !domain.HasCaptureExposure(f[8], f[9]) {
		return nil
	}
	if !uuid.MatchString(f[0]) || !strings.HasPrefix(f[3], owner+"/") || !safeThumb.MatchString(f[3]) || !strings.Contains(f[3], "/"+f[0]+"_") || len(f[1]) != 32 {
		return errors.New("invalid or mismatched preview record")
	}
	stamp, e := strconv.ParseInt(f[2], 10, 64)
	if e != nil {
		return errors.New("invalid date")
	}
	face, e := strconv.ParseFloat(f[4], 64)
	if e != nil {
		return errors.New("invalid area")
	}
	rows[f[0]] = &asset{ID: f[0], Version: f[1], Revision: f[5], Stamp: stamp, Face: face, SeedSnow: f[6] == "t", SeedPortrait: f[7] == "t", faces: f[10], path: f[3]}
	return nil
}

type vector [dim]float32

func unit(v *vector) error {
	var n float64
	for _, z := range v {
		n += float64(z) * float64(z)
	}
	if n <= 0 || math.IsInf(n, 0) || math.IsNaN(n) {
		return errors.New("invalid embedding")
	}
	for i := range v {
		v[i] /= float32(math.Sqrt(n))
	}
	return nil
}
func unpack(s string) (vector, error) {
	var v vector
	b, e := base64.StdEncoding.DecodeString(s)
	if e != nil || len(b) != 4+dim*4 || binary.BigEndian.Uint16(b) != dim {
		return v, errors.New("unexpected vector format")
	}
	for i := range v {
		v[i] = math.Float32frombits(binary.BigEndian.Uint32(b[4+i*4:]))
	}
	return v, unit(&v)
}
func vectors(ctx context.Context, owner string, rows map[string]*asset, ids []string, fn func(*asset, vector)) error {
	if len(ids) == 0 {
		return nil
	}
	if !uuid.MatchString(owner) {
		return errors.New("invalid account")
	}
	// 冷启动也只读取筛选后的向量。
	if len(ids) > 4096 {
		for len(ids) > 0 {
			n := min(len(ids), 4096)
			if err := vectors(ctx, owner, rows, ids[:n], fn); err != nil {
				return err
			}
			ids = ids[n:]
		}
		return nil
	}
	for _, id := range ids {
		if !uuid.MatchString(id) {
			return errors.New("invalid asset")
		}
	}
	filter := " AND a.id IN ('" + strings.Join(ids, "','") + "')"
	q := `SELECT a.id,s.xmin::text,translate(encode(vector_send(s.embedding),'base64'),chr(10),'') FROM smart_search s JOIN asset a ON a.id=s."assetId" WHERE a."ownerId"='` + owner + `' and a.type='IMAGE' and a.visibility='timeline' AND a.status='active' and a."deletedAt" is null and not a."isOffline"` + filter
	return stream(ctx, q, func(f []string) error {
		if len(f) != 3 {
			return errors.New("invalid vector row")
		}
		a := rows[f[0]]
		if a == nil || a.Revision != f[1] {
			return nil
		}
		v, err := unpack(f[2])
		if err != nil {
			return err
		}
		fn(a, v)
		return nil
	})
}

// 使用现有 NAS 编码器一次性编码固定公开提示词。缓存绑定模型和提示词，图库向量不落地。
func promptVectors(ctx context.Context) ([]vector, error) {
	path := "prompts-" + digest(model + strings.Join(prompts, "|"))[:12] + ".json"
	var vs []vector
	if data, e := os.ReadFile(path); e == nil && json.Unmarshal(data, &vs) == nil && len(vs) == len(prompts) {
		return vs, nil
	}
	var script bytes.Buffer
	fmt.Fprintln(&script, `set -eu
ip=$(/usr/local/bin/docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}' immich_machine_learning | cut -d' ' -f1)
test -n "$ip"`)
	vs = nil
	for _, p := range prompts {
		if strings.ContainsAny(p, "'\r\n") {
			return nil, errors.New("unsafe prompt")
		}
		fmt.Fprintf(&script, `curl -fsS --max-time 90 --form-string 'entries={"clip":{"textual":{"modelName":"%s","options":{"language":"en"}}}}' --form-string 'text=%s' "http://$ip:3003/predict"
echo
`, model, p)
	}
	cmd := remote(ctx, "sh -s")
	cmd.Stdin = &script
	data, e := cmd.Output()
	if e != nil {
		return nil, e
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	for {
		var raw struct{ Clip string }
		e = decoder.Decode(&raw)
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, e
		}
		var values []float32
		if json.Unmarshal([]byte(raw.Clip), &values) != nil || len(values) != dim {
			return nil, errors.New("bad prompt dimension")
		}
		v := vector(values)
		if err := unit(&v); err != nil {
			return nil, err
		}
		vs = append(vs, v)
	}
	if len(vs) != len(prompts) {
		return nil, errors.New("incomplete prompt encoding")
	}
	data, e = json.Marshal(vs)
	if e != nil {
		return nil, e
	}
	return vs, os.WriteFile(path, data, 0600)
}

func feedback(ctx context.Context, owner string, rows map[string]*asset) (map[string][2]string, error) {
	if !uuid.MatchString(owner) {
		return nil, errors.New("invalid owner")
	}
	cmd := remote(ctx, `cd /volume1/docker/immich/photo-edit-workbench || exit 1
if test -s .framing/feedback.sqlite; then sqlite3 -readonly .framing/feedback.sqlite "select id,version,snowLabel,portraitLabel,x,y from feedback where owner='`+owner+`' order by id"; fi`)
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	labels := map[string][2]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "|")
		if len(f) != 6 {
			return nil, errors.New("invalid feedback")
		}
		if a := rows[f[0]]; a != nil && a.Version == f[1] {
			labels[a.ID] = [2]string{f[2], f[3]}
			a.snowConfirmed = f[2] == "yes" || f[2] == "example"
			a.portraitConfirmed = f[3] == "yes" || f[3] == "example"
			a.portraitRejected = f[3] == "no"
			a.Priority = a.snowConfirmed || a.portraitConfirmed
			x, ex := strconv.ParseFloat(f[4], 64)
			y, ey := strconv.ParseFloat(f[5], 64)
			if ex == nil && ey == nil && x >= 0 && x <= 1 && y >= 0 && y <= 1 {
				a.manual = &[2]float64{x, y}
			}
		}
	}
	return labels, nil
}

func keys[T any](m map[string]T) []string {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
