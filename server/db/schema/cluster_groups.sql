-- 仅供 sqlc 分析原迁移创建的请求表；Go API 不执行此 DDL。
CREATE TABLE public.cluster_group_request (
 id uuid DEFAULT public.uuid_generate_v4() NOT NULL,
 "clusterGroupId" uuid NOT NULL,
 "userId" uuid NOT NULL,
 "createdAt" timestamptz DEFAULT now() NOT NULL
);
