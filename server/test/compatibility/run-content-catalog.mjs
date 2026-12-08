/**
 * 用独占、无网络 PostgreSQL 容器运行全局内容目录事务测试，不连接真实图库或已有服务。
 * 输入为 build/content-postgres.test（先用 CGO_ENABLED=0 go test -c 构建）；输出测试断言及清理回执。
 * 只移除本轮创建且所有权标签一致的容器与匿名卷，数据库和媒体不会持久化到宿主目录。
 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { setTimeout } from 'node:timers/promises';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../../..');
const binary = resolve(root, 'build/content-postgres.test');
assert(existsSync(binary), 'Build the static content-postgres.test binary first');
const suffix = randomBytes(6).toString('hex');
const owner = 'unimich-content-test-' + suffix;
const database = 'unimich_content_test_' + suffix;
const label = 'com.unimich.content-test';
let created = false;
const migration = readFileSync(resolve(root, 'server/src/schema/migrations/1796688000000-ForkGlobalContentStorage.ts'), 'utf8');
const statements = [...migration.matchAll(/await sql\.raw\(`([\s\S]*?)`\)\.execute\(db\)/g)].map(value => value[1]);
assert.equal(statements.length, 2, 'Expected one up and one guarded down statement');
assert.equal(statements[0], readFileSync(resolve(root, 'server/go-api/db/schema/content_storage.sql'), 'utf8'));
const rollback = resolve(root, 'build/content-rollback.sql');
writeFileSync(rollback, statements[1]);

/** docker 使用固定参数数组执行命令；args 不经过 shell，返回 UTF-8 输出，失败抛出执行错误。 */
function docker(args) {
  return execFileSync('docker', args, { encoding: 'utf8', maxBuffer: 8 * 1024 * 1024 });
}

try {
  const image = JSON.parse(docker(['image', 'inspect', 'postgres:16-alpine']))[0].Id;
  docker(['create', '--name', owner, '--label', label + '=' + owner, '--network', 'none', '--memory', '512m',
    '-e', 'POSTGRES_HOST_AUTH_METHOD=trust', '-e', 'POSTGRES_DB=' + database, image]);
  created = true;
  for (const [source, target] of [
    [binary, '/tmp/content-postgres.test'],
    [resolve(root, 'server/go-api/db/schema/content_storage.sql'), '/tmp/content-schema.sql'],
    [resolve(root, 'server/go-api/internal/domain/testdata/backup-image.json'), '/tmp/content-fixture.json'],
    [rollback, '/tmp/content-rollback.sql'],
  ]) docker(['cp', source, owner + ':' + target]);
  docker(['start', owner]);
  let ready = false;
  for (let attempt = 0; attempt < 80; attempt++) {
    try { docker(['exec', owner, 'pg_isready', '-h', '127.0.0.1', '-U', 'postgres', '-d', database]); ready = true; break; }
    catch { await setTimeout(250); }
  }
  assert(ready, 'Owned PostgreSQL did not become ready');
  const result = docker(['exec',
    '-e', 'UNIMICH_CONTENT_TEST_URL=postgres://postgres@127.0.0.1/' + database + '?sslmode=disable',
    '-e', 'UNIMICH_CONTENT_TEST_DDL=/tmp/content-schema.sql',
    '-e', 'UNIMICH_CONTENT_TEST_FIXTURE=/tmp/content-fixture.json',
    '-e', 'UNIMICH_CONTENT_TEST_ROLLBACK=/tmp/content-rollback.sql',
    owner, '/tmp/content-postgres.test', '-test.run', '^TestContentCatalogOwnedDatabase$', '-test.v', '-test.timeout', '50s']);
  process.stdout.write(result);
  console.log(JSON.stringify({ kind: 'content_catalog_transactions', image, productionTouched: false, httpAcceptance: false }));
} finally {
  if (created) {
    const container = JSON.parse(docker(['inspect', owner]))[0];
    assert.equal(container.Config.Labels[label], owner, 'Refusing to remove an unowned container');
    docker(['rm', '--force', '--volumes', owner]);
    assert.equal(docker(['ps', '-a', '--filter', 'name=^/' + owner + '$', '--format', '{{.Names}}']).trim(), '');
    console.log(JSON.stringify({ kind: 'content_catalog_cleanup', verified: true }));
  }
}
