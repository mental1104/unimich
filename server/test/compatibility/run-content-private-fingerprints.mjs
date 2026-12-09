/**
 * 用 API 回放的同一批私人原片和 EXIF 副本验证 Go 本体指纹与无损恢复；不代替 API 全局去重验收。
 * 参数：独占栈状态目录、私人样本目录、已通过 HTTP 回放的证据目录。依赖 build/content-domain.test 静态测试程序。
 * 样本仅复制到所属 worker 的本轮临时目录，结束精确清理；仓库仅保存测试代码。
 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
import { basename, dirname, isAbsolute, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';

const [state, samples, run] = process.argv.slice(2);
assert([state, samples, run].every(value => value && isAbsolute(value)), 'Absolute private test paths required');
const root = resolve(dirname(fileURLToPath(import.meta.url)), '../../..');
const identity = JSON.parse(readFileSync(resolve(state, 'identity.json')));
assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(resolve(state)).digest('hex').slice(0, 10));
assert(resolve(run).startsWith(resolve(state, 'runs') + '/'));
const http = JSON.parse(readFileSync(resolve(run, 'summary.json')));
assert(http.passed && http.apiImage === identity.api && http.workerImage === identity.worker, 'Matching completed HTTP run required');

/** docker 对固定参数 args 调用 Docker；所有路径均为本轮私有样本或所属容器路径。 */
function docker(args) { return execFileSync('docker', args, { encoding: 'utf8', maxBuffer: 4 * 1024 * 1024 }); }

const worker = identity.project + '-worker-1';
const inspected = JSON.parse(docker(['inspect', worker]))[0];
assert.equal(inspected.Image, identity.worker);
assert.equal(inspected.Config.Labels['com.docker.compose.project'], identity.project);
assert(inspected.Mounts.every(value => value.Type === 'volume' && value.Name.startsWith(identity.project + '_')));
const manifest = JSON.parse(readFileSync(resolve(samples, 'manifest.json')));
const folder = '/tmp/content-api-test-' + randomBytes(8).toString('hex');
const attempt = resolve(run, 'fingerprints-' + Date.now() + '-' + randomBytes(4).toString('hex'));
mkdirSync(attempt, { mode: 0o700 });
const fixture = { samples: manifest.samples.map(value => ({ format: value.format, file: value.file, sha256: value.sha256,
  variant: ['jpeg', 'png', 'heic'].includes(value.format) ? 'exif-' + value.file : '' })) };
const fixtureFile = resolve(attempt, 'fingerprint-fixtures.json');
writeFileSync(fixtureFile, JSON.stringify(fixture), { mode: 0o600 });
let failed = false, result = '';
try {
  docker(['exec', worker, 'node', '-e', "require('fs').mkdirSync(process.argv[1],{mode:448})", folder]);
  for (const sample of fixture.samples) {
    assert.equal(basename(sample.file), sample.file);
    docker(['cp', resolve(samples, sample.file), worker + ':' + folder + '/' + sample.file]);
    if (sample.variant) docker(['cp', resolve(run, sample.variant), worker + ':' + folder + '/' + sample.variant]);
  }
  docker(['cp', fixtureFile, worker + ':' + folder + '/fixtures.json']);
  docker(['cp', resolve(root, 'build/content-domain.test'), worker + ':' + folder + '/content-domain.test']);
  result = docker(['exec', '-e', 'UNIMICH_CONTENT_PRIVATE_SAMPLES=' + folder, worker, folder + '/content-domain.test', '-test.run', '^TestContentAuthorizedSamples$', '-test.v']);
} catch (error) { failed = true; result = String(error.stdout ?? '') + String(error.stderr ?? ''); }
finally {
  docker(['exec', worker, 'node', '-e', "const p=process.argv[1];if(!/^\\/tmp\\/content-api-test-[a-f0-9]+$/.test(p))throw Error('Invalid owned path');require('fs').rmSync(p,{recursive:true,force:true})", folder]);
  writeFileSync(resolve(attempt, 'private-fingerprints.log'), result, { mode: 0o600 });
}
const summary = { kind: 'private_content_fingerprints', passed: !failed, formats: fixture.samples.map(value => value.format), sourceMutations: 0,
  globalHTTPDeduplicationVerified: false, temporaryFilesCleaned: true, evidence: resolve(attempt, 'private-fingerprints.log') };
writeFileSync(resolve(attempt, 'summary.json'), JSON.stringify(summary, null, 2), { mode: 0o600 });
writeFileSync(resolve(run, 'private-fingerprints.json'), JSON.stringify(summary, null, 2), { mode: 0o600 });
console.log(JSON.stringify(summary));
if (failed) { process.stdout.write(result); process.exitCode = 1; }
