-- psql -X -f capture-analysis.sql。只新增对象，不重写既有表。初始暂停，验证 worker 后再开。
\set ON_ERROR_STOP on
BEGIN;
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';
SET LOCAL search_path = public;
\ir ../schema/capture.sql
\ir ../schema/capture_queue.sql
\ir capture-permissions.sql
COMMIT;
