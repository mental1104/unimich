-- 仅供 sqlc 类型生成，运行时不执行 DDL；真实 FK/唯一约束保持原迁移。
CREATE TABLE public.fork_search_preset_folder(id uuid PRIMARY KEY,"userId" uuid NOT NULL REFERENCES public."user"(id),name text NOT NULL,UNIQUE("userId",name));
CREATE TABLE public.fork_search_preset(id uuid PRIMARY KEY,"userId" uuid NOT NULL REFERENCES public."user"(id),name text NOT NULL,"folderId" uuid REFERENCES public.fork_search_preset_folder(id) ON DELETE SET NULL,"sortOrder" integer NOT NULL DEFAULT 0,conditions jsonb NOT NULL,UNIQUE("userId",name));
