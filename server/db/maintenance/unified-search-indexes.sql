-- 仅在获得生产数据库迁移授权并保存schema/索引清单后执行；不能置于事务内。
-- lock_timeout只约束等待锁，不限制索引构建；失败时检查indisvalid后再安排重试。
\set ON_ERROR_STOP on
SET lock_timeout='2s';
SET statement_timeout='30min';
-- 可选的统一搜索性能索引；不改资产字段、已有迁移、照片或向量。
-- 生产在线安装使用db/maintenance/unified-search-indexes.sql，未经授权不得执行。
CREATE OR REPLACE FUNCTION public.fork_search_short_grams_v1(input text)
RETURNS text[] LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
 WITH normalized AS MATERIALIZED(SELECT lower(public.f_unaccent(coalesce(input,''))) AS value)
 SELECT ARRAY(SELECT DISTINCT substr(value,position,width)
 FROM normalized,generate_series(1,char_length(value))position,generate_series(1,2)width
 WHERE position+width-1<=char_length(value));
$$;
CREATE INDEX CONCURRENTLY IF NOT EXISTS fork_unified_description_trgm_idx ON public.asset_exif USING gin(public.f_unaccent(description) gin_trgm_ops);
CREATE INDEX CONCURRENTLY IF NOT EXISTS fork_unified_path_trgm_idx ON public.asset USING gin(public.f_unaccent("originalPath") gin_trgm_ops);
CREATE INDEX CONCURRENTLY IF NOT EXISTS fork_unified_description_short_idx ON public.asset_exif USING gin(public.fork_search_short_grams_v1(description));
CREATE INDEX CONCURRENTLY IF NOT EXISTS fork_unified_filename_short_idx ON public.asset USING gin(public.fork_search_short_grams_v1("originalFileName"));
CREATE INDEX CONCURRENTLY IF NOT EXISTS fork_unified_path_short_idx ON public.asset USING gin(public.fork_search_short_grams_v1("originalPath"));
CREATE INDEX CONCURRENTLY IF NOT EXISTS fork_unified_ocr_short_idx ON public.ocr_search USING gin(public.fork_search_short_grams_v1(text));

SELECT c.relname,i.indisvalid,i.indisready FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid
WHERE c.relname LIKE 'fork_unified_%' ORDER BY c.relname;
DO $$ BEGIN
 IF (SELECT count(*) FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid WHERE i.indisvalid AND i.indisready AND c.relname=ANY(ARRAY['fork_unified_description_trgm_idx','fork_unified_path_trgm_idx','fork_unified_description_short_idx','fork_unified_filename_short_idx','fork_unified_path_short_idx','fork_unified_ocr_short_idx']))<>6
 THEN RAISE EXCEPTION 'Unified search indexes are incomplete or invalid';END IF;
END $$;
