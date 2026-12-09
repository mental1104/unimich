-- name: WaitMicroservicesStopped :exec
-- 后台启动器运行原 microservices 时持共享租约；维护启动只短暂取得独占租约确认所有后台已退出。
SELECT pg_advisory_lock(hashtext('unimich_microservices_active'));

-- name: ReleaseMicroservicesGate :exec
SELECT pg_advisory_unlock(hashtext('unimich_microservices_active'));

-- name: WaitMaintenanceComplete :exec
-- 与上游普通 worker bootstrap 一致，数据库恢复尚持有 621 时不得启动正常服务；内部恢复健康探针跳过。
SELECT pg_advisory_lock(621);

-- name: TryWorkerSharedLease :one
-- 与原后台监督器共用 session 级共享租约；恢复必须取得同键独占租约后才能继续。
SELECT pg_try_advisory_lock_shared(hashtext('unimich_microservices_active'));

-- name: ReleaseWorkerSharedLease :one
SELECT pg_advisory_unlock_shared(hashtext('unimich_microservices_active'));
