-- 先回退到旧API（或移除可选索引探测后重启），再按需清理这些性能对象。
-- 不删除资产、EXIF、OCR或向量；旧API本身无需删除索引即可运行。
\set ON_ERROR_STOP on
SET lock_timeout='2s';
DROP INDEX CONCURRENTLY IF EXISTS public.fork_unified_description_trgm_idx;
DROP INDEX CONCURRENTLY IF EXISTS public.fork_unified_path_trgm_idx;
DROP INDEX CONCURRENTLY IF EXISTS public.fork_unified_description_short_idx;
DROP INDEX CONCURRENTLY IF EXISTS public.fork_unified_filename_short_idx;
DROP INDEX CONCURRENTLY IF EXISTS public.fork_unified_path_short_idx;
DROP INDEX CONCURRENTLY IF EXISTS public.fork_unified_ocr_short_idx;
DROP FUNCTION IF EXISTS public.fork_search_short_grams_v1(text);
