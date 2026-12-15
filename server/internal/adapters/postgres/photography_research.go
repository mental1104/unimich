package postgres

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"strings"
)

// 单条只读流复核可见性和原片版本；不读取照片和直方图数组。
func (s *MediaStore) ScanResearch(ctx context.Context, owner string, scope ports.ResearchScope, fields []string, from, to string, visit func([]ports.ResearchPhoto) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL statement_timeout='12s'; SET LOCAL jit=off; SET LOCAL max_parallel_workers_per_gather=0; SET LOCAL work_mem='4MB'`); err != nil {
		return err
	}

	// 表达式仅来自代码内白名单；请求不能拼接 SQL 或自行指定数据源。
	expressions := map[string]string{
		"focal": `ex."focalLength"`, "aperture": `ex."fNumber"`, "iso": `ex.iso`,
		"ev": `c.compensation_ev`, "wb": `c.wb_mode`, "temperature": `c.temperature_k`, "focus": `c.focus_mode`, "metering": `c.metering_mode`,
		"brightness": `(SELECT sum((ordinal-1)*n)::float8/nullif(h.pixel_count,0) FROM unnest(h.luma_bins) WITH ORDINALITY AS bins(n,ordinal))`,
		"black":      `h.luma0_ratio*100`, "white": `h.luma255_ratio*100`, "histogramSource": `h.pixel_source`, "histogramSpace": `h.color_space`, "histogramVersion": `h.algorithm_version`,
	}
	projection := []string{`'camera',CASE WHEN nullif(btrim(ex.model),'') IS NOT NULL THEN btrim(concat_ws(' ',ex.make,ex.model)) END,'day',to_char(a."localDateTime",'YYYY-MM-DD'),'hour',to_char(a."localDateTime",'HH24'),'month',to_char(a."localDateTime",'YYYY-MM')`, `'lens',nullif(ex."lensModel",'')`,
		`'year',extract(year FROM a."localDateTime")`, `'rating',ex.rating`, `'favorite',CASE WHEN a."isFavorite" THEN 'yes' ELSE 'no' END`}
	capture, histogram := false, false
	for _, id := range fields {
		if expression, ok := expressions[id]; ok {
			projection = append(projection, "'"+id+"',"+expression)
			capture = capture || strings.HasPrefix(expression, "c.")
			histogram = histogram || strings.Contains(expression, "h.")
		}
	}
	joins := ``
	if capture {
		joins += ` LEFT JOIN fork_asset_capture c ON c.asset_id=a.id AND c.source_revision=fork_capture_revision(a)`
	}
	if histogram {
		joins += ` LEFT JOIN fork_asset_histogram h ON h.asset_id=a.id AND h.source_revision=fork_capture_revision(a) AND NOT a."isEdited"`
	}
	rows, err := tx.Query(ctx, `SELECT a.id::text,
 md5(encode(a.checksum,'hex') || ':' || a."isEdited"::text || ':' || coalesce(f."updateId"::text,'')),
 coalesce(ex."fNumber"::text,''),coalesce(ex."exposureTime",''),jsonb_build_object(`+strings.Join(projection, ",")+`)
 FROM asset a JOIN asset_exif ex ON ex."assetId"=a.id
 LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='preview' AND f."isEdited"=a."isEdited"`+joins+`
 WHERE a."ownerId"=$1 AND a.type='IMAGE' AND a.visibility='timeline' AND a.status='active'
 AND a."deletedAt" IS NULL AND NOT a."isOffline"
 AND ex."fNumber">0 AND ex."fNumber"<'Infinity'::float8 AND nullif(btrim(ex."exposureTime",E' \t\n\r'),'') IS NOT NULL
 AND (nullif($2,'')::date IS NULL OR a."localDateTime">=nullif($2,'')::date)
 AND (nullif($3,'')::date IS NULL OR a."localDateTime"<nullif($3,'')::date+1)
 AND ($4::text[] IS NULL OR btrim(concat_ws(' ',ex.make,ex.model))=ANY($4))
 AND ($5::uuid[] IS NULL OR a.id=ANY($5))
 ORDER BY a.id`, owner, from, to, scope.Models, scope.IDs)

	if err != nil {
		return err
	}
	defer rows.Close()
	batch := make([]ports.ResearchPhoto, 0, 512)
	for rows.Next() {
		var p ports.ResearchPhoto
		var raw []byte
		if err = rows.Scan(&p.ID, &p.Version, &p.Aperture, &p.Shutter, &raw); err != nil {
			return err
		}
		// 与已有摄影 DAG/单张复盘共用严格口径；仅有型号或零分母不能授予资格。
		if !domain.HasCaptureExposure(p.Aperture, p.Shutter) {
			continue
		}
		if err = json.Unmarshal(raw, &p.Values); err != nil {
			return err
		}
		batch = append(batch, p)
		if len(batch) == 512 {
			if err = visit(batch); err != nil {
				return err
			}
			batch = batch[:0]
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(batch) > 0 {
		if err = visit(batch); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
