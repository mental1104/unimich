-- 仅在已核验 asset_video 备份后运行。保持 bps，不缩放或截断历史码率。
\set ON_ERROR_STOP on
BEGIN;
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '60s';
LOCK TABLE public.asset_video IN ACCESS EXCLUSIVE MODE;
DO $migration$
DECLARE
  current_type regtype := pg_typeof((NULL::public.asset_video).bitrate);
BEGIN
  IF current_type = 'integer'::regtype THEN
    ALTER TABLE public.asset_video ALTER COLUMN bitrate TYPE bigint;
  ELSIF current_type <> 'bigint'::regtype THEN
    RAISE EXCEPTION 'Unexpected asset_video.bitrate type: %', current_type;
  END IF;
END
$migration$;
COMMIT;
