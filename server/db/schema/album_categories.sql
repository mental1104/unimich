-- 仅声明原 Fork 个人目录表供 sqlc 编译，不运行迁移或更改相簿实体。
CREATE TABLE public.fork_album_category(id uuid PRIMARY KEY,"userId" uuid NOT NULL REFERENCES public."user"(id),name text NOT NULL,UNIQUE("userId",name));
CREATE TABLE public.fork_album_group_category("userId" uuid NOT NULL REFERENCES public."user"(id),"groupName" text NOT NULL,"categoryId" uuid NOT NULL REFERENCES public.fork_album_category(id) ON DELETE CASCADE,PRIMARY KEY("userId","groupName"));
