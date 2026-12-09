-- 从冻结 worker 的隔离迁移结果导出，仅供 sqlc 编译，不执行 DDL。
CREATE TABLE public.passkey (
    id uuid DEFAULT public.uuid_generate_v4() NOT NULL,
    name character varying,
    "credentialId" character varying NOT NULL,
    "publicKey" bytea NOT NULL,
    counter bigint DEFAULT 0 NOT NULL,
    transports character varying[] NOT NULL,
    "backedUp" boolean DEFAULT false NOT NULL,
    "deviceType" character varying NOT NULL,
    "userId" uuid NOT NULL,
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL,
    "updatedAt" timestamp with time zone DEFAULT now() NOT NULL,
    "usedAt" timestamp with time zone,
    "updateId" uuid DEFAULT public.immich_uuid_v7() NOT NULL
);
