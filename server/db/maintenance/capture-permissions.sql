-- 兼容 DBA 与应用分属不同角色的部署。只授权现有 asset 所有者操作新派生表。
DO $access$
DECLARE app_role regrole := (SELECT relowner::regrole FROM pg_class WHERE oid='public.asset'::regclass);
BEGIN
    EXECUTE format('GRANT SELECT ON public.fork_capture_control TO %s',app_role);
    EXECUTE format('GRANT SELECT,INSERT,UPDATE ON public.fork_capture_queue,public.fork_asset_capture,public.fork_asset_histogram TO %s',app_role);
    EXECUTE format('GRANT SELECT,INSERT,DELETE ON public.fork_asset_capture_region TO %s',app_role);
END $access$;
