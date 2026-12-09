-- 来自 AuthChallengeTable，仅供 sqlc 分析，不由 Go 启动执行 DDL；保持既有表名/过期语义。
CREATE TABLE public.auth_challenge (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),type varchar NOT NULL,challenge varchar NOT NULL UNIQUE,
 "userId" uuid REFERENCES public."user"(id) ON UPDATE CASCADE ON DELETE CASCADE,
 "createdAt" timestamptz NOT NULL DEFAULT now(),"expiresAt" timestamptz NOT NULL
);
