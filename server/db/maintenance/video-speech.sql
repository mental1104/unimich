-- 只新增 Fork 派生表。由图库所有者运行，停止工作进程即可保留数据回退。
BEGIN;
SET LOCAL lock_timeout='2s';
SET LOCAL statement_timeout='30s';
SET LOCAL search_path=public;
CREATE TABLE fork_video_transcript (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  "assetId" uuid NOT NULL REFERENCES asset(id) ON DELETE CASCADE,
  "sourceChecksum" bytea NOT NULL CHECK (octet_length("sourceChecksum") > 0),
  "streamIndex" smallint NOT NULL DEFAULT 0 CHECK ("streamIndex" >= 0),
  "pipelineVersion" text NOT NULL CHECK ("pipelineVersion" <> ''),
  "modelName" text,
  state text NOT NULL CHECK (state IN ('subtitles','noAudio','noSpeech','uncertain','failed')),
  language text,
  device text NOT NULL CHECK (device IN ('nas','cuda')),
  "createdAt" timestamptz NOT NULL DEFAULT now(),
  UNIQUE (id,"assetId"), UNIQUE ("assetId","sourceChecksum","streamIndex","pipelineVersion"),
  CHECK (state <> 'subtitles' OR (language IS NOT NULL AND language <> '' AND "modelName" IS NOT NULL))
);
CREATE TABLE fork_video_transcript_cue (
  "transcriptId" uuid NOT NULL REFERENCES fork_video_transcript(id) ON DELETE CASCADE,
  ordinal integer NOT NULL CHECK (ordinal >= 1),
  "startMs" integer NOT NULL CHECK ("startMs" >= 0),
  "endMs" integer NOT NULL CHECK ("endMs" > "startMs"),
  text text NOT NULL CHECK (btrim(text) <> ''),
  confidence real CHECK (confidence BETWEEN 0 AND 1),
  PRIMARY KEY ("transcriptId",ordinal)
);
CREATE INDEX fork_video_transcript_cue_start ON fork_video_transcript_cue ("transcriptId","startMs");

-- 只发布当前音轨的一份正文。外键同时校验资产，禁止错误关联到另一个账号的字幕。
CREATE TABLE fork_video_transcript_search (
  "assetId" uuid PRIMARY KEY,
  "transcriptId" uuid NOT NULL,
  text text NOT NULL CHECK (btrim(text) <> ''),
  language text NOT NULL,
  "updatedAt" timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY ("transcriptId","assetId") REFERENCES fork_video_transcript(id,"assetId") ON DELETE CASCADE
);
CREATE INDEX fork_video_transcript_trgm ON fork_video_transcript_search USING gin(f_unaccent(text) gin_trgm_ops);
CREATE INDEX fork_video_transcript_short ON fork_video_transcript_search USING gin(fork_search_short_grams_v1(text));

-- 版本切换与 worker 重算之间不暴露旧对白。权限仍由外部资产查询按会话过滤。
CREATE VIEW fork_video_transcript_current AS
SELECT s.* FROM fork_video_transcript_search s
JOIN fork_video_transcript t ON t.id=s."transcriptId"
JOIN asset a ON a.id=s."assetId"
LEFT JOIN fork_asset_version v ON v."assetId"=a.id AND v.current
WHERE a.type='VIDEO' AND a."deletedAt" IS NULL AND NOT a."isOffline"
AND t."sourceChecksum"=coalesce(v."fileSHA1",a."contentChecksum",a.checksum)
AND t."streamIndex"=0 AND t."pipelineVersion"='speech-v1' AND t.state='subtitles';
COMMIT;
