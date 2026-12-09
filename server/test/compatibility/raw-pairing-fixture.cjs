/** 冻结 TS StackRepository 的真实 PostgreSQL 差分基线；只接受专属 loopback 测试库，不读媒体。 */
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { createRequire } = require('node:module');
const r = createRequire('/usr/src/app/server/package.json');
const { Kysely, PostgresDialect } = r('kysely');
const { Pool } = r('pg');
const { StackRepository } = r('./dist/repositories/stack.repository.js');

/** reset 在本轮专属库重建固定最小表并参数化装载 item，不执行夹具中的任意 SQL。 */
async function reset(pool, schema, item) {
  await pool.query(schema);
  for (const asset of item.assets) {
    await pool.query('INSERT INTO public.asset(id,"ownerId","originalFileName","originalPath","libraryId","isExternal",visibility,type,"deletedAt") VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)',
      [asset.id,asset.ownerId,asset.name,asset.path,asset.libraryId,asset.isExternal,asset.visibility,asset.type,asset.deletedAt]);
    await pool.query('INSERT INTO public.asset_exif("assetId",model,"dateTimeOriginal") VALUES($1,$2,$3)',[asset.id,asset.model,asset.capturedAt]);
    if (asset.editUpload) await pool.query('INSERT INTO public.fork_photo_edit_version VALUES($1,\'upload\')',[asset.id]);
  }
  for (const stack of item.stacks) await pool.query('INSERT INTO public.stack VALUES($1,$2,$3)',[stack.id,stack.ownerId,stack.primaryAssetId]);
  for (const asset of item.assets) if (asset.stackId) await pool.query('UPDATE public.asset SET "stackId"=$1 WHERE id=$2',[asset.stackId,asset.id]);
}

/** main 执行原仓库方法、重复/并发调用并回读全部成员关系，输出独立基线。 */
async function main() {
  const url = new URL(process.env.UNIMICH_RAW_PAIR_DATABASE_URL);
  assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
  const input = JSON.parse(fs.readFileSync('/tmp/raw-pairing-cases.json','utf8'));
  const schema = fs.readFileSync('/tmp/raw-pairing-schema.sql','utf8');
  const pool = new Pool({ connectionString:url.toString(),max:4 });
  const db = new Kysely({ dialect:new PostgresDialect({pool}) });
  const repository = new StackRepository(db), results=[];
  try {
    for (const item of input.cases) {
      await reset(pool,schema,item);
      let changed;
      if(item.concurrent) changed=(await Promise.all(item.anchors.map(id=>repository.autoStackRawPair(id,item.ownerId)))).map(id=>id||'').sort();
      else changed=[await repository.autoStackRawPair(item.assetId,item.ownerId)||''];
      const repeat=await repository.autoStackRawPair(item.assetId,item.ownerId)||'';
      const assets=(await pool.query('SELECT id,"stackId" FROM public.asset ORDER BY id')).rows;
      const stacks=(await pool.query('SELECT id,"ownerId","primaryAssetId" FROM public.stack ORDER BY id')).rows;
      results.push({id:item.id,changed,repeat,assets,stacks});
    }
    const unicode={names:input.unicodeNames,lower:input.unicodeNames.map(name=>name.toLocaleLowerCase()),indices:input.unicodeNames.map((_,index)=>index).sort((left,right)=>input.unicodeNames[left].localeCompare(input.unicodeNames[right]))};
    console.log(JSON.stringify({kind:'raw_pair_repository_sql_only',icu:process.versions.icu,locale:new Intl.Collator().resolvedOptions(),unicode,cases:results}));
  } finally { await db.destroy(); }
}
module.exports = { reset };
if (require.main === module) main().catch(error=>{console.error(error);process.exitCode=1;});
