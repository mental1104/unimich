-- 仅供 sqlc 编译原回忆表；不执行 DDL，审计及更新触发器仍由原 worker/schema 维护。
CREATE TABLE public.memory (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 "createdAt" timestamptz NOT NULL DEFAULT now(),"updatedAt" timestamptz NOT NULL DEFAULT now(),"deletedAt" timestamptz,
 "ownerId" uuid NOT NULL REFERENCES public."user"(id),type varchar NOT NULL,data jsonb NOT NULL,
 "isSaved" boolean NOT NULL DEFAULT false,"memoryAt" timestamptz NOT NULL,"seenAt" timestamptz,"showAt" timestamptz,"hideAt" timestamptz,
 "updateId" uuid NOT NULL DEFAULT gen_random_uuid()
);
CREATE TABLE public.memory_asset (
 "memoriesId" uuid NOT NULL REFERENCES public.memory(id) ON DELETE CASCADE,"assetId" uuid NOT NULL REFERENCES public.asset(id) ON DELETE CASCADE,
 "createdAt" timestamptz NOT NULL DEFAULT now(),"updatedAt" timestamptz NOT NULL DEFAULT now(),"updateId" uuid NOT NULL DEFAULT gen_random_uuid(),PRIMARY KEY("memoriesId","assetId")
);
