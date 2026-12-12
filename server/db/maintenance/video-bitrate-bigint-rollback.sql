-- 仅在没有超出 int4 范围的记录时允许回退。已有高码率视频时保留 bigint，禁止截断或删除记录。
\set ON_ERROR_STOP on
BEGIN;
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '60s';
LOCK TABLE public.asset_video IN ACCESS EXCLUSIVE MODE;
DO $rollback$
DECLARE
  current_type regtype := pg_typeof((NULL::public.asset_video).bitrate);
BEGIN
  IF current_type = 'bigint'::regtype THEN
    IF EXISTS (SELECT FROM public.asset_video WHERE bitrate NOT BETWEEN -2147483648 AND 2147483647) THEN
      RAISE EXCEPTION 'Cannot narrow asset_video.bitrate without data loss';
    END IF;
    ALTER TABLE public.asset_video ALTER COLUMN bitrate TYPE integer;
  ELSIF current_type <> 'integer'::regtype THEN
    RAISE EXCEPTION 'Unexpected asset_video.bitrate type: %', current_type;
  END IF;
END
$rollback$;
COMMIT;
