/** 离线运行原生修图工具并用冻结 Sharp 独立核验；依次接收参照目录、候选镜像、ELF 绝对路径、全新证据目录。仅工件验证，不代表 HTTP 通过。 */
import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { chmodSync, existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { resolve } from 'node:path';

const [goldensArg, imageArg, binaryArg, outputArg] = process.argv.slice(2);
assert([goldensArg, binaryArg, outputArg].every(value => value?.startsWith('/')) && imageArg, 'Explicit absolute artifact paths and image required');
const goldens = resolve(goldensArg), binary = resolve(binaryArg), output = resolve(outputArg);
assert(!existsSync(output) && !output.startsWith(goldens + '/'), 'Fresh separate output required');
const manifest = JSON.parse(readFileSync(resolve(goldens, 'manifest.json')));
assert.equal(manifest.kind, 'original_photo_edit_image_artifacts');
const original = 'sha256:cbcc339d27998713a88421c80824bdb2b8e91f8a7966f326c1c9c3d301ceb754';
assert.equal(manifest.image, original);
assert(readFileSync(binary).subarray(0, 4).equals(Buffer.from([127, 69, 76, 70])), 'ELF required');
const image = JSON.parse(execFileSync('docker', ['image', 'inspect', imageArg]))[0].Id;
mkdirSync(output, { recursive: true, mode: 0o700 });
chmodSync(output, 0o700);
mkdirSync(resolve(output, 'files'));
mkdirSync(resolve(output, 'logs'));
// 回读实际镜像内 ELF，避免只验证宿主机挂载的工具而漏掉打包错误；临时容器始终不启动。
const artifactContainer = execFileSync('docker', ['create', '--network', 'none', '--read-only',
  '--entrypoint', '/usr/local/bin/unimich-photo-edit-image', image, 'inspect', '/unused'], { encoding: 'utf8' }).trim();
assert(/^[a-f0-9]{64}$/.test(artifactContainer), 'Invalid owned artifact container');
try {
  execFileSync('docker', ['cp', artifactContainer + ':/usr/local/bin/unimich-photo-edit-image', resolve(output, 'candidate-binary')]);
} finally {
  execFileSync('docker', ['rm', artifactContainer]);
}
assert.equal(hash(readFileSync(resolve(output, 'candidate-binary'))), hash(readFileSync(binary)), 'Packaged binary differs from the built artifact');

/** 对只读 bytes 返回 SHA-256；用于独立核验输入和候选可执行文件，失败直接抛出。 */
function hash(bytes) { return createHash('sha256').update(bytes).digest('hex'); }

/** 在无网络、只读根目录和受限资源下执行一次图像操作，保存完整诊断。
 * @param operation 固定内部操作名。
 * @param name 已验证的合成输入文件名。
 * @param origin original 为原始合成文件，preview 为候选预览；只影响 histogram 的输入。
 * @returns 候选退出状态和 stdout；无终态退出码直接失败，不重启其他服务。
 */
function run(operation, name, origin = 'original') {
  assert(['inspect', 'preview', 'histogram'].includes(operation));
  assert(/^[a-zA-Z0-9-]+\.[a-z0-9]+$/.test(name), 'Invalid synthetic input name');
  assert(['original', 'preview'].includes(origin));
  const input = origin === 'preview' ? '/out/files/' + name + '.jpg' : '/goldens/inputs/' + name;
  const args = [operation, input, ...(operation === 'preview' ? ['/out/files/' + name + '.jpg'] : [])];
  const result = spawnSync('docker', ['run', '--rm', '--network', 'none', '--read-only', '--tmpfs', '/tmp',
    '--cpu-shares', '256', '--memory', '768m', '-e', 'VIPS_CONCURRENCY=1',
    '-e', 'LD_LIBRARY_PATH=/usr/local/lib/unimich-photo-edit:/usr/local/lib:/lib/x86_64-linux-gnu:/usr/lib/x86_64-linux-gnu',
    '-e', 'FONTCONFIG_PATH=/etc/fonts', '--entrypoint', '/usr/local/bin/unimich-photo-edit-image',
    '-e', 'MAGICK_CONFIGURE_PATH=/etc/ImageMagick',
    '-v', goldens + ':/goldens:ro', '-v', output + ':/out', image, ...args],
  { encoding: 'utf8', maxBuffer: 1024 * 1024 });
  writeFileSync(resolve(output, 'logs', name + '.' + operation + '.' + origin + '.stdout'), result.stdout ?? '');
  writeFileSync(resolve(output, 'logs', name + '.' + operation + '.' + origin + '.stderr'), result.stderr ?? String(result.error ?? ''));
  assert(result.status !== null, 'Candidate invocation has no terminal exit status');
  assert(![125, 126, 127].includes(result.status), 'Docker infrastructure or executable startup failed');
  return { status: result.status, stdout: result.stdout };
}

const executions = [];
for (const item of manifest.cases) {
  assert.equal(hash(readFileSync(resolve(goldens, 'inputs', item.name))), item.inputSHA256, 'Input artifact drift');
  executions.push({ name: item.name, inspect: run('inspect', item.name), preview: run('preview', item.name),
    histogram: run('histogram', item.name, 'preview'), sourceHistogram: run('histogram', item.name) });
}
const failures = manifest.failures.map(item => ({ ...item, actual: run(item.operation, item.name) }));
writeFileSync(resolve(output, 'executions.json'), JSON.stringify({ executions, failures }, null, 2));

// 原版只读解码候选产物，比较编码 SHA、完整像素、尺寸与 ICC；不从候选的自报统计推断图像正确。
const verify = String.raw`
import fs from 'node:fs'; import sharp from 'sharp'; import {createHash} from 'node:crypto';
const manifest=JSON.parse(fs.readFileSync('/goldens/manifest.json'));
/** 对候选 bytes 返回十六进制 SHA-256，不修改输入。 */
function hash(bytes) { return createHash('sha256').update(bytes).digest('hex'); }
const rows=[];
for(const item of manifest.cases) {
  try {
    const bytes=fs.readFileSync('/out/files/'+item.name+'.jpg'),metadata=await sharp(bytes).metadata(),raw=await sharp(bytes).raw().toBuffer();
    rows.push({name:item.name,preview:{sha256:hash(bytes),bytes:bytes.length,width:metadata.width,height:metadata.height,
      channels:metadata.channels,hasProfile:metadata.hasProfile,rawSHA256:hash(raw)}});
  } catch { rows.push({name:item.name,error:'Candidate preview unavailable or undecodable'}); }
}
process.stdout.write(JSON.stringify(rows));
`;
const decoded = JSON.parse(execFileSync('docker', ['run', '--rm', '--network', 'none', '--read-only', '--tmpfs', '/tmp',
  '-e', 'VIPS_CONCURRENCY=1', '--entrypoint', 'node', '-v', goldens + ':/goldens:ro', '-v', output + ':/out:ro',
  '-w', '/usr/src/app/server', original, '--input-type=module', '-e', verify], { encoding: 'utf8', maxBuffer: 2 * 1024 * 1024 }));
const cases = manifest.cases.map(item => {
  const execution = executions.find(value => value.name === item.name), actual = decoded.find(value => value.name === item.name);
  const differences = [];
  try { assert.equal(execution.inspect.status, 0); assert.deepEqual(JSON.parse(execution.inspect.stdout), item.metadata); }
  catch { differences.push('metadata'); }
  try { assert.equal(execution.preview.status, 0); assert.deepEqual(actual.preview, item.preview); }
  catch { differences.push('preview'); }
  try { assert.equal(execution.histogram.status, 0); assert.deepEqual(JSON.parse(execution.histogram.stdout), item.histogram); }
  catch { differences.push('histogram'); }
  try { assert.equal(execution.sourceHistogram.status, 0); assert.deepEqual(JSON.parse(execution.sourceHistogram.stdout), item.sourceHistogram); }
  catch { differences.push('sourceHistogram'); }
  return { name: item.name, passed: differences.length === 0, differences, actual, expected: item };
});
const summary = { kind: 'native_photo_edit_image_artifact_comparison', image, binarySHA256: hash(readFileSync(binary)),
  originalImage: original, sourceSHA256: manifest.sourceSHA256, cases: cases.length,
  passed: cases.filter(item => item.passed).length, failures: failures.map(item => ({ name: item.name, exitCode: item.actual.status, rejected: item.actual.status === 1 })),
  overallPassed: cases.every(item => item.passed) && failures.every(item => item.actual.status === 1),
  normalization: 'None: metadata, encoded bytes, all decoded RGB pixels and histogram doubles compared exactly', httpAcceptance: false };
writeFileSync(resolve(output, 'cases.json'), JSON.stringify(cases, null, 2));
writeFileSync(resolve(output, 'summary.json'), JSON.stringify(summary, null, 2));
console.log(JSON.stringify(summary));
if (!summary.overallPassed) process.exitCode = 1;
