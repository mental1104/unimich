-- 仅供sqlc生成类型；与1794385000000-ForkPhotoEditWorkbench原迁移一致，运行时不执行DDL。
-- 工作台保留源ID历史，因此原表没有到asset/user的外键，不新增级联删除。
CREATE TABLE public.fork_photo_edit_version (
 id uuid PRIMARY KEY,
 "ownerId" uuid NOT NULL,
 "assetId" uuid NOT NULL,
 "assetName" text NOT NULL,
 "parentId" uuid,
 kind text NOT NULL CHECK(kind IN ('codex','upload')),
 editor text,
 filename text NOT NULL,
 extension text NOT NULL,
 note text NOT NULL,
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','ready','failed')),
 "committedAt" timestamptz,
 "createdAt" timestamptz NOT NULL DEFAULT now()
);
