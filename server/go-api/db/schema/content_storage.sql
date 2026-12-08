-- 全局内容存储的新增结构；旧 asset checksum 和 iPhone 引用字段保持原义。
-- 此文件是新表 DDL 的生成源，API 启动不会执行它；迁移只能通过现有迁移入口显式进行。
CREATE TABLE public.fork_content_object (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  "fingerprintVersion" integer NOT NULL CHECK ("fingerprintVersion" > 0),
  kind text NOT NULL CHECK (kind IN ('whole-file', 'image-body')),
  format text NOT NULL,
  fingerprint text NOT NULL,
  path text NOT NULL UNIQUE,
  "fileSHA256" bytea NOT NULL CHECK (octet_length("fileSHA256") = 32),
  "byteSize" bigint NOT NULL CHECK ("byteSize" > 0),
  state text NOT NULL DEFAULT 'ready' CHECK (state IN ('ready', 'deleting')),
  "createdAt" timestamptz NOT NULL DEFAULT now(),
  UNIQUE ("fingerprintVersion", kind, fingerprint)
);

-- 每个版本独立保存完整文件身份和恢复配方；引用不从属于另一用户的资产。
-- 所有保留版本（包括回收站和历史版本）均计入内容引用；清除版本才解除引用。
CREATE TABLE public.fork_asset_version (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  "assetId" uuid NOT NULL REFERENCES public.asset(id) ON DELETE CASCADE,
  "contentId" uuid NOT NULL REFERENCES public.fork_content_object(id) ON DELETE RESTRICT,
  revision bigint NOT NULL CHECK (revision > 0),
  current boolean NOT NULL DEFAULT true,
  "fileSHA1" bytea NOT NULL CHECK (octet_length("fileSHA1") = 20),
  "fileSHA256" bytea NOT NULL CHECK (octet_length("fileSHA256") = 32),
  "fileSize" bigint NOT NULL CHECK ("fileSize" > 0),
  recovery bytea,
  "createdAt" timestamptz NOT NULL DEFAULT now(),
  UNIQUE ("assetId", revision)
);
CREATE UNIQUE INDEX fork_asset_version_current_idx ON public.fork_asset_version ("assetId") WHERE current;
CREATE INDEX fork_asset_version_content_idx ON public.fork_asset_version ("contentId");

-- 成功指纹与失败/待处理状态分开建模，缺行不能解释为没有重复。
CREATE TABLE public.fork_content_index (
  "assetId" uuid NOT NULL REFERENCES public.asset(id) ON DELETE CASCADE,
  "fingerprintVersion" integer NOT NULL CHECK ("fingerprintVersion" > 0),
  status text NOT NULL CHECK (status IN ('pending', 'ready', 'failed', 'changed')),
  signature text,
  kind text CHECK (kind IN ('whole-file', 'image-body')),
  format text,
  fingerprint text,
  "fileSHA1" bytea CHECK (octet_length("fileSHA1") = 20),
  "fileSHA256" bytea CHECK (octet_length("fileSHA256") = 32),
  "errorCode" text,
  "checkedAt" timestamptz,
  PRIMARY KEY ("assetId", "fingerprintVersion"),
  CHECK (status <> 'ready' OR (signature IS NOT NULL AND kind IS NOT NULL AND format IS NOT NULL
    AND fingerprint IS NOT NULL AND "fileSHA1" IS NOT NULL AND "fileSHA256" IS NOT NULL AND "checkedAt" IS NOT NULL))
);
CREATE INDEX fork_content_index_lookup_idx ON public.fork_content_index ("fingerprintVersion", kind, fingerprint) WHERE status = 'ready';

-- 全局启用门禁默认关闭；只有存量完整核验及所有写入/读取/删除入口接入后才能开放。
CREATE TABLE public.fork_content_catalog (
  "fingerprintVersion" integer PRIMARY KEY CHECK ("fingerprintVersion" > 0),
  ready boolean NOT NULL DEFAULT false,
  generation bigint NOT NULL DEFAULT 1 CHECK (generation > 0),
  "verifiedAt" timestamptz
);
