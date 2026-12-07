/** 在离线候选镜像执行Go工作台适配器集成测试；参数为候选镜像、已编译Go测试ELF、原版合成参照目录、全新证据目录。无数据库或图库挂载，跳过测试视为失败。 */
import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { chmodSync, existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { resolve } from 'node:path';

const [imageArg, binaryArg, goldensArg, outputArg] = process.argv.slice(2);
assert(imageArg && [binaryArg, goldensArg, outputArg].every(value => value?.startsWith('/')), 'Explicit image and absolute artifact paths required');
const binary = resolve(binaryArg), goldens = resolve(goldensArg), output = resolve(outputArg);
assert(!existsSync(output) && !output.startsWith(goldens + '/'), 'Fresh separate evidence output required');
const manifest = JSON.parse(readFileSync(resolve(goldens, 'manifest.json')));
assert.equal(manifest.kind, 'original_photo_edit_image_artifacts');
assert(manifest.cases.length >= 30 && manifest.cases.every(item => item.metadataInput === 'buffer'), 'Actual source upload Buffer reference required');
const bytes = readFileSync(binary);
assert(bytes.subarray(0, 4).equals(Buffer.from([127, 69, 76, 70])), 'Native Go test ELF required');
const image = JSON.parse(execFileSync('docker', ['image', 'inspect', imageArg]))[0].Id;
mkdirSync(output, { recursive: true, mode: 0o700 });
chmodSync(output, 0o700);
const result = spawnSync('docker', ['run', '--rm', '--network', 'none', '--read-only', '--tmpfs', '/tmp',
  '--memory', '768m', '--cpu-shares', '256', '--entrypoint', '/workspace.test',
  '-e', 'UNIMICH_PHOTO_EDIT_NATIVE_GOLDENS=/goldens', '-v', binary + ':/workspace.test:ro',
  '-v', goldens + ':/goldens:ro', image, '-test.v', '-test.run', 'TestPhotoEditWorkspace(RootIsolation|Native)$'],
{ encoding: 'utf8', maxBuffer: 4 * 1024 * 1024 });
writeFileSync(resolve(output, 'stdout.log'), result.stdout ?? '');
writeFileSync(resolve(output, 'stderr.log'), result.stderr ?? String(result.error ?? ''));
const stdout = result.stdout ?? '', stderr = result.stderr ?? '';
const names = [...stdout.matchAll(/--- PASS: TestPhotoEditWorkspaceNative\/([^\s]+)/g)].map(item => item[1]).sort();
const expected = manifest.cases.map(item => item.name).sort();
const roots = [...stdout.matchAll(/--- PASS: TestPhotoEditWorkspaceRootIsolation\/([^\s]+)/g)].map(item => item[1]);
const passed = result.status === 0 && !/SKIP|FAIL/.test(stdout + stderr) && JSON.stringify(names) === JSON.stringify(expected) && roots.length >= 12 &&
  /--- PASS: TestPhotoEditWorkspaceNative \(/.test(stdout) && /--- PASS: TestPhotoEditWorkspaceRootIsolation \(/.test(stdout);
const summary = { kind: 'native_go_photo_edit_workspace_integration', image,
  testBinarySHA256: createHash('sha256').update(bytes).digest('hex'), exitCode: result.status,
  sourceBufferCases: expected.length, executedCases: names.length, rootIsolationCases: roots.length,
  positiveUploads: manifest.cases.filter(item => item.metadata.uploadAccepted).length,
  referenceSourceSHA256: manifest.sourceSHA256, overallPassed: passed, skipped: /SKIP/.test(stdout + stderr),
  checks: ['actual native FD input/output', 'source Buffer metadata', 'original uploaded bytes', 'source encoded preview and histogram',
    'owner/version 0700 and original image 0600', 'UUID collision preserves prior bytes', 'failed upload directory removal',
    'pre-cancelled upload has no version', 'private input temporary cleanup', 'root overlap and symlink isolation', 'outside sentinel unchanged'],
  databaseAccess: false, assetsImported: false, httpAcceptance: false };
writeFileSync(resolve(output, 'summary.json'), JSON.stringify(summary, null, 2));
console.log(JSON.stringify(summary));
if (!passed) process.exitCode = 1;
