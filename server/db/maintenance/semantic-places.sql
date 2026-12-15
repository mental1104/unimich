-- 复用 unified-search-indexes.sql 的短词函数。并发创建，不阻止 EXIF 写入。
SET lock_timeout='3s';
SET max_parallel_maintenance_workers=0;
SET maintenance_work_mem='32MB';
CREATE INDEX CONCURRENTLY IF NOT EXISTS fork_semantic_place_short ON asset_exif USING gin(public.fork_search_short_grams_v1(coalesce(city,'')||' '||coalesce(state,'')||' '||coalesce(country,'')));
CREATE INDEX CONCURRENTLY IF NOT EXISTS fork_semantic_place_long ON asset_exif USING gin(public.f_unaccent(coalesce(city,'')||' '||coalesce(state,'')||' '||coalesce(country,'')) gin_trgm_ops);
