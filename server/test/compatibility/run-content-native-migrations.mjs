/** 在所属隔离 PostgreSQL 新建专用数据库，运行真实 133 份 Go 迁移与重入测试，结束删除精确测试库。输入：隔离状态目录。 */
import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
import { readFileSync, writeFileSync, mkdirSync } from 'node:fs';
import { resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
const state = resolve(process.argv[2]);
const identity = JSON.parse(readFileSync(resolve(state, 'identity.json')));
assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(state).digest('hex').slice(0, 10));
const container = identity.project + '-database-1';
const inspected = JSON.parse(execFileSync('docker', ['inspect', container]))[0];
assert.equal(inspected.Image, identity.postgres);
assert.equal(inspected.Config.Labels['com.docker.compose.project'], identity.project);
assert.equal(Object.keys(inspected.HostConfig.PortBindings ?? {}).length, 0);
assert(inspected.Mounts.every(value => value.Type === 'volume' && value.Name.startsWith(identity.project + '_')));
const password = JSON.parse(readFileSync(resolve(state, 'compose.json'))).services.database.environment.POSTGRES_PASSWORD;
const suffix = randomBytes(8).toString('hex');
const database = 'contract_restore1970_mig_' + suffix + '_native';
const output = resolve(state, 'runs', 'native-migrations-' + suffix); mkdirSync(output, { mode: 0o700 });
const target = '/tmp/content-migrations-' + suffix + '.test';
const root = resolve(dirname(fileURLToPath(import.meta.url)), '../../..');
let created = false, passed = false;
/** sql 仅在已验证所属的目录库创建/删除本轮精确数据库，失败不回显凭据。 */
function sql(statement) {
  const result = spawnSync('docker', ['exec', '-i', container, 'psql', '-XAtq', '-v', 'ON_ERROR_STOP=1', '-U', 'postgres', '-d', 'postgres'], { input: statement, encoding: 'utf8' });
  assert.equal(result.status, 0, 'Owned migration database operation failed'); return result.stdout.trim();
}
try {
  assert.equal(sql(`SELECT count(*) FROM pg_database WHERE datname='${database}';`), '0');
  sql(`CREATE DATABASE "${database}";`); created = true;
  execFileSync('docker', ['cp', resolve(root, 'build/content-migrations.test'), container + ':' + target]);
  const result = spawnSync('docker', ['exec', '-e', 'PGHOST=127.0.0.1', '-e', 'PGUSER=postgres', '-e', 'PGPASSWORD=' + password,
    '-e', 'PGDATABASE=' + database, '-e', 'UNIMICH_RESTORE_MIGRATIONS_DATABASE=' + database,
    container, target, '-test.run', '^TestNativeRestoreMigrationsOwnedDatabase$', '-test.v', '-test.timeout', '120s'], { encoding: 'utf8', timeout: 125000 });
  writeFileSync(resolve(output, 'test.log'), (result.stdout ?? '') + (result.stderr ?? ''), { mode: 0o600 });
  assert.equal(result.status, 0, 'Native migration assertions failed; inspect private evidence'); passed = true;
} finally {
  if (created) { sql(`DROP DATABASE "${database}" WITH(FORCE);`); assert.equal(sql(`SELECT count(*) FROM pg_database WHERE datname='${database}';`), '0'); }
  const summary = { kind: 'native_content_migrations', migrations: 133, passed, dedicatedDatabaseRemoved: created, productionTouched: false, evidence: output };
  writeFileSync(resolve(output, 'summary.json'), JSON.stringify(summary), { mode: 0o600 }); console.log(JSON.stringify(summary));
}
