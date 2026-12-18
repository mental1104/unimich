package main

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// 只持有短写事务。推理期间视频可能被删除、换版或转为离线，发布前再次校验。
func save(ctx context.Context, a asset, r result) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	db, err := pgx.Connect(ctx, "")
	if err != nil {
		return err
	}
	defer db.Close(ctx)
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error { return publishTranscript(ctx, tx, a, r) })
}

func publishTranscript(ctx context.Context, tx pgx.Tx, a asset, r result) error {
	if (r.State == "subtitles") != (len(r.Cues) > 0) {
		return invalid
	}
	var id string
	err := tx.QueryRow(ctx, `WITH source AS (
 SELECT a.id FROM asset a LEFT JOIN fork_asset_version v ON v."assetId"=a.id AND v.current
 WHERE a.id=$1 AND coalesce(v."fileSHA1",a."contentChecksum",a.checksum)=$2
 AND a.type='VIDEO' AND a.visibility='timeline' AND a."deletedAt" IS NULL AND NOT a."isOffline"
 FOR UPDATE OF a)
 INSERT INTO fork_video_transcript("assetId","sourceChecksum","pipelineVersion","modelName",state,language,device)
 SELECT id,$2,'speech-v1',case when $3 in ('subtitles','uncertain') then 'large-v3-turbo-q5_0' end,$3,nullif($4,''),$5 FROM source
 ON CONFLICT ("assetId","sourceChecksum","streamIndex","pipelineVersion") DO UPDATE SET
 state=excluded.state,language=excluded.language,device=excluded.device,"modelName"=excluded."modelName","createdAt"=now()
 RETURNING id::text`, a.id, a.checksum, r.State, r.Language, r.Device).Scan(&id)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM fork_video_transcript_cue WHERE "transcriptId"=$1`, id); err != nil {
		return err
	}
	if len(r.Cues) == 0 {
		_, err = tx.Exec(ctx, `DELETE FROM fork_video_transcript_search WHERE "assetId"=$1`, a.id)
		return err
	}
	lines := make([]string, len(r.Cues))
	last := 0
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"fork_video_transcript_cue"}, []string{"transcriptId", "ordinal", "startMs", "endMs", "text", "confidence"}, pgx.CopyFromSlice(len(r.Cues), func(i int) ([]any, error) {
		c := r.Cues[i]
		if c.StartMS < last || c.EndMS <= c.StartMS || c.StartMS >= a.duration || strings.TrimSpace(c.Text) == "" {
			return nil, invalid
		}
		last = min(c.EndMS, a.duration)
		lines[i] = c.Text
		return []any{id, i + 1, c.StartMS, last, c.Text, c.Confidence}, nil
	}))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fork_video_transcript_search("assetId","transcriptId",text,language)
 VALUES($1,$2,$3,$4) ON CONFLICT ("assetId") DO UPDATE SET "transcriptId"=excluded."transcriptId",
 text=excluded.text,language=excluded.language,"updatedAt"=now()`, a.id, id, strings.Join(lines, "\n"), r.Language)
	return err
}
