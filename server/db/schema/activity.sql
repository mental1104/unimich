-- 仅声明原 activity 表供 sqlc 类型生成；不执行迁移，约束/触发器归原 worker。
CREATE TABLE public.activity (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 "createdAt" timestamptz NOT NULL DEFAULT now(),
 "updatedAt" timestamptz NOT NULL DEFAULT now(),
 "albumId" uuid NOT NULL REFERENCES public.album(id) ON DELETE CASCADE,
 "userId" uuid NOT NULL REFERENCES public."user"(id) ON DELETE CASCADE,
 "assetId" uuid REFERENCES public.asset(id) ON DELETE CASCADE,
 comment text,
 "isLiked" boolean NOT NULL DEFAULT false,
 "updateId" uuid NOT NULL DEFAULT gen_random_uuid()
);
