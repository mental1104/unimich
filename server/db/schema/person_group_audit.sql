-- 来自 PersonGroupAuditTable，仅供 sqlc 分析；不由 Go worker 执行 DDL 或改写审计迁移。
CREATE TABLE public.person_group_audit (
 id uuid PRIMARY KEY DEFAULT public.immich_uuid_v7(),"personGroupId" uuid NOT NULL,"clusterGroupId" uuid NOT NULL,
 "deletedAt" timestamptz NOT NULL DEFAULT clock_timestamp()
);
