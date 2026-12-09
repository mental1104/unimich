-- 专属空测试库的最小关系夹具；驱动在执行前验证随机库名前缀和 loopback。
-- 不作为生产迁移，故意不包含生产触发器；原始资源、用户和磁盘文件不进入测试。
DROP TABLE IF EXISTS public.fork_asset_task_status,public.fork_photo_edit_version,public.asset_exif,public.asset,public.stack CASCADE;
DROP SEQUENCE IF EXISTS public.raw_pair_test_ids;
CREATE SEQUENCE public.raw_pair_test_ids;
CREATE TABLE public.asset(id uuid PRIMARY KEY,"ownerId" uuid NOT NULL,"originalFileName" varchar NOT NULL,"originalPath" varchar NOT NULL,"libraryId" uuid,"isExternal" boolean NOT NULL DEFAULT false,visibility varchar NOT NULL DEFAULT 'timeline',type varchar NOT NULL DEFAULT 'IMAGE',"deletedAt" timestamptz,"stackId" uuid,"updatedAt" timestamptz NOT NULL DEFAULT '1970-01-01');
CREATE TABLE public.stack(id uuid PRIMARY KEY DEFAULT ('90000000-0000-4000-8000-'||lpad(nextval('public.raw_pair_test_ids')::text,12,'0'))::uuid,"ownerId" uuid NOT NULL,"primaryAssetId" uuid NOT NULL UNIQUE REFERENCES public.asset(id) ON DELETE CASCADE);
ALTER TABLE public.asset ADD FOREIGN KEY("stackId") REFERENCES public.stack(id) ON DELETE SET NULL;
CREATE TABLE public.asset_exif("assetId" uuid PRIMARY KEY REFERENCES public.asset(id) ON DELETE CASCADE,model varchar,"dateTimeOriginal" timestamptz);
CREATE TABLE public.fork_photo_edit_version(id uuid PRIMARY KEY,kind varchar NOT NULL);

CREATE TABLE public.fork_asset_task_status("assetId" uuid NOT NULL REFERENCES public.asset(id) ON DELETE CASCADE,"taskName" varchar NOT NULL,status varchar NOT NULL,attempts integer NOT NULL DEFAULT 0,generation integer NOT NULL DEFAULT 1,"queuedAt" timestamptz,"startedAt" timestamptz,"completedAt" timestamptz,"failedAt" timestamptz,"errorMessage" text,"createdAt" timestamptz NOT NULL DEFAULT now(),"updatedAt" timestamptz NOT NULL DEFAULT now(),PRIMARY KEY("assetId","taskName"));
