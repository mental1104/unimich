-- 默认仅补缺。使用 psql -v scope=failed -v stage=capture-analysis -v maker=Apple -v camera='iPhone XS' -f capture-backfill.sql。
-- 可选 scope 为 missing / outdated / failed / all。每页独立提交，中断后可重新补缺。
\set ON_ERROR_STOP on
\if :{?scope}
\else
\set scope missing
\endif
\if :{?stage}
\else
\set stage capture-analysis
\endif
\if :{?maker}
\else
\set maker ''
\endif
\if :{?camera}
\else
\set camera ''
\endif
\if :{?version}
\else
\set version 1
\endif
SET lock_timeout='2s';
SET statement_timeout='60s';
WITH pages AS (
    SELECT id,row_number() OVER (ORDER BY id) AS rn FROM asset
), bounds AS (
    SELECT id FROM pages WHERE rn%2048=0
    UNION SELECT 'ffffffff-ffff-ffff-ffff-ffffffffffff'::uuid
)
SELECT format('SELECT fork_capture_backfill(%L,%L,%L,NULLIF(%L, ''''),NULLIF(%L, ''''),%L,%L);',
    :'stage',:'scope',:'version',:'maker',:'camera',
    lag(id,1,'00000000-0000-0000-0000-000000000000'::uuid) OVER (ORDER BY id),id)
FROM bounds ORDER BY id
\gexec
