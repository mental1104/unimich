/** 对已归属本任务的空隔离库执行工作台适配器测试。
 * 参数为ts-state或go-fresh-state绝对目录；GO可指定工具链。连接秘密仅传入子进程环境，结果写到私有runs目录。
 */
import fs from 'node:fs';
import assert from 'node:assert/strict';
import {execFileSync, spawnSync} from 'node:child_process';
import {createHash, randomBytes} from 'node:crypto';
import {fileURLToPath} from 'node:url';
const [state] = process.argv.slice(2);
assert(state?.startsWith('/'));
assert(['ts-state', 'go-fresh-state'].includes(state.split('/').at(-1)));
const identity = JSON.parse(fs.readFileSync(state + '/identity.json'));
assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(state).digest('hex').slice(0, 10));
const name = identity.project + '-database-1';
const db = JSON.parse(execFileSync('docker', ['inspect', name]))[0];
assert.equal(db.Image, identity.postgres);
assert.equal(db.Config.Labels['com.docker.compose.project'], identity.project);
assert(db.Mounts.every(m => m.Type === 'volume' && m.Name.startsWith(identity.project + '_')));
assert(JSON.parse(execFileSync('docker', ['network', 'inspect', identity.project + '_default']))[0].Internal);
assert(!db.HostConfig.PortBindings || Object.keys(db.HostConfig.PortBindings).length === 0);
const env = Object.fromEntries(db.Config.Env.map(value => {
  const at = value.indexOf('=');
  return [value.slice(0, at), value.slice(at + 1)];
}));
const url = new URL('postgres://' + db.NetworkSettings.Networks[identity.project + '_default'].IPAddress + ':5432/immich');
url.username = env.POSTGRES_USER ?? 'postgres';
url.password = env.POSTGRES_PASSWORD ?? '';
url.searchParams.set('sslmode', 'disable');
url.searchParams.set('application_name', identity.project);
/** counts 独立核验资产、版本、库和非管理员用户；从不输出凭据或资料行。 */
function counts() {
  return execFileSync('docker', ['exec', name, 'psql', '-XAtq', '-v', 'ON_ERROR_STOP=1', '-U', 'postgres', '-d', 'immich', '-c',
    'SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM fork_photo_edit_version),(SELECT count(*)FROM library),(SELECT count(*)FROM "user" WHERE "isAdmin"=false);'], {encoding: 'utf8'}).trim();
}
assert.equal(counts(), '0|0|0|0');
const runID = 'photoeditstore1970-' + Date.now() + '-' + randomBytes(3).toString('hex');
const output = state + '/runs/' + runID;
fs.mkdirSync(output, {recursive: true, mode: 0o700});
const result = spawnSync(process.env.GO ?? 'go', ['test', '-v', './internal/adapters/postgres', '-run', '^TestPhotoEditStoreDatabase$', '-count=1'], {
  cwd: fileURLToPath(new URL('../', import.meta.url)),
  env: {...process.env, UNIMICH_PHOTO_EDIT_TEST_DATABASE_URL: url.href, UNIMICH_PHOTO_EDIT_TEST_PROJECT: identity.project},
  encoding: 'utf8', timeout: 90000, maxBuffer: 4 * 1024 * 1024,
});
let log = (result.stdout ?? '') + '\n' + (result.stderr ?? '');
log = log.replaceAll(url.href, '<redacted-test-connection>');
if (env.POSTGRES_PASSWORD) log = log.replaceAll(env.POSTGRES_PASSWORD, '<redacted>');
fs.writeFileSync(output + '/go-test.sanitized.log', log, {mode: 0o600});
const emptyAfter = counts() === '0|0|0|0';
const passed = result.status === 0 && log.includes('--- PASS: TestPhotoEditStoreDatabase') && !log.includes('--- SKIP:');
const proof = {runID, project: identity.project, postgresImage: identity.postgres, actualDatabaseTestPassed: passed,
  emptyBeforeAndAfter: emptyAfter, transactionRolledBack: passed && emptyAfter, httpRoutesAdded: 0, evidence: output};
fs.writeFileSync(output + '/summary.json', JSON.stringify(proof, null, 2));
console.log(JSON.stringify(proof, null, 2));
assert(passed && emptyAfter, 'Owned photo edit database test failed; sanitized evidence retained');
