-- 由图库所有者运行。回退先恢复旧 API，保留来源表和外键，无需改写原关系。
BEGIN;
SET LOCAL lock_timeout='2s';
SET LOCAL statement_timeout='15s';
CREATE TABLE public.fork_asset_tag_source (
 "assetId" uuid NOT NULL,
 "tagId" uuid NOT NULL,
 source text NOT NULL CHECK(source IN ('manual','api','rule','model','import')),
 "createdAt" timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY ("assetId","tagId",source),
 FOREIGN KEY ("assetId","tagId") REFERENCES public.tag_asset("assetId","tagId") ON DELETE CASCADE ON UPDATE CASCADE
);
COMMIT;
