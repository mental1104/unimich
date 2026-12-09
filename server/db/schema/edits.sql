-- 原 asset_edit 的 sqlc 分析声明；编辑 API 与面孔坐标换算复用原表，不执行迁移。
CREATE TABLE public.asset_edit (
 id uuid DEFAULT public.uuid_generate_v4() NOT NULL,
 "assetId" uuid NOT NULL,
 action character varying NOT NULL,
 parameters jsonb NOT NULL,
 sequence integer NOT NULL,
 "updatedAt" timestamptz DEFAULT now() NOT NULL,
 "updateId" uuid DEFAULT public.immich_uuid_v7() NOT NULL
);
