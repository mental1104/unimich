-- 仅供 sqlc 编译原通知表，不执行迁移或代替原清理任务。
CREATE TABLE public.notification (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),"createdAt" timestamptz NOT NULL DEFAULT now(),"updatedAt" timestamptz NOT NULL DEFAULT now(),"deletedAt" timestamptz,
 "updateId" uuid NOT NULL DEFAULT gen_random_uuid(),"userId" uuid REFERENCES public."user"(id) ON DELETE CASCADE,
 level varchar NOT NULL DEFAULT 'info',type varchar NOT NULL DEFAULT 'info',data jsonb,title varchar NOT NULL,description text,"readAt" timestamptz
);
