package postgres

import (
	"context"
	"strings"

	"github.com/mental1104/immich/server/internal/domain"
)

// 每页一次查询，按已授权的资产 ID 走字幕主键，只把首段或展开后的分页结果送到客户端。
func (s *MediaStore) SpeechMatches(ctx context.Context, user string, elevated bool, q domain.SmartSearchRequest, ids []string, after, limit int) (map[string]domain.SpeechMatches, error) {
	if !s.speechIndexed || len(ids) == 0 || q.Query == nil || q.Candidates {
		return nil, nil
	}
	b, err := s.unifiedBase(ctx, user, elevated, q)
	if err != nil {
		return nil, err
	}
	b.conditions = append(b.conditions, "asset.id=ANY("+b.bind(ids)+"::uuid[])")
	var terms []string
	for _, term := range domain.SemanticTerms(*q.Query) {
		terms = append(terms, b.lexicalContains("c.text", term.Text))
	}
	if len(terms) == 0 {
		return nil, nil
	}
	sql := `WITH allowed AS MATERIALIZED (
 SELECT DISTINCT asset.id FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE ` + strings.Join(b.conditions, " AND ") + `)
 SELECT a.id::text,m.ordinal,m."startMs",m."endMs",m.text,m.total
 FROM allowed a JOIN fork_video_transcript_current vt ON vt."assetId"=a.id
 CROSS JOIN LATERAL (
 SELECT c.*,count(*) over() AS total FROM fork_video_transcript_cue c
 WHERE c."transcriptId"=vt."transcriptId" AND c.ordinal>` + b.bind(after) + ` AND (` + strings.Join(terms, " OR ") + `)
 ORDER BY c.ordinal LIMIT ` + b.bind(limit) + `) m ORDER BY a.id,m.ordinal`
	rows, err := s.pool.Query(ctx, sql, b.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]domain.SpeechMatches)
	for rows.Next() {
		var id string
		var c domain.SpeechMatch
		var total int
		if err = rows.Scan(&id, &c.Ordinal, &c.StartMS, &c.EndMS, &c.Text, &total); err != nil {
			return nil, err
		}
		hit := out[id]
		hit.Total = total
		hit.Cues = append(hit.Cues, c)
		out[id] = hit
	}
	return out, rows.Err()
}

// AssetCaptions 只读取当前内容版本已发布的时间轴，未安装字幕索引时仍可播放。
func (s *MediaStore) AssetCaptions(ctx context.Context, id string) ([]domain.SpeechMatch, error) {
	if !s.speechIndexed {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT c.ordinal,c."startMs",c."endMs",c.text
 FROM fork_video_transcript_current t JOIN fork_video_transcript_cue c ON c."transcriptId"=t."transcriptId"
 WHERE t."assetId"=$1 ORDER BY c.ordinal`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cues []domain.SpeechMatch
	for rows.Next() {
		var c domain.SpeechMatch
		if err := rows.Scan(&c.Ordinal, &c.StartMS, &c.EndMS, &c.Text); err != nil {
			return nil, err
		}
		cues = append(cues, c)
	}
	return cues, rows.Err()
}
