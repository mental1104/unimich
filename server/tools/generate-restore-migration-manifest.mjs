/** 从原 TS 迁移文件名生成只读恢复校验清单；不修改迁移、数据库或迁移账本，不执行迁移。 */
import {readdirSync,writeFileSync}from'node:fs';
import {dirname,resolve}from'node:path';
import {fileURLToPath}from'node:url';
import {createHash}from'node:crypto';
const root=resolve(dirname(fileURLToPath(import.meta.url)),'..');const names=readdirSync(resolve(root,'db/history/src/schema/migrations')).filter(name=>name.endsWith('.ts')&&!name.endsWith('.d.ts')).map(name=>name.slice(0,-3)).sort();
const record={source:'server/db/history/src/schema/migrations/*.ts',baseline:'v3.4.2 plus retained fork migrations',policy:'Validate exact current migration set. Applying pending migrations is not implemented.',sha256:createHash('sha256').update(names.join('\n')).digest('hex'),names};writeFileSync(resolve(root,'internal/adapters/backup/restore-migrations.json'),JSON.stringify(record,null,2)+'\n');console.log(JSON.stringify({migrations:names.length,sha256:record.sha256}));
