-- 先停领取，再回切已备份的 worker 和 API。保留分析结果、待处理项和旧白平衡供恢复。
-- 仅在已部署 capture-analysis.sql 的库执行。完全清除派生数据需另行确认。
\set ON_ERROR_STOP on
BEGIN;
SET LOCAL lock_timeout = '2s';
UPDATE public.fork_capture_control SET concurrency=0,reconcile=false;
COMMIT;
