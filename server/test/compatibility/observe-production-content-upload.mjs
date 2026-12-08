/**
 * 按明确授权在生产创建一个普通测试用户，上传既有账号的五份原样样本并保留结果供人工查看。
 * 参数：--production-upload-observation、源 API 容器、私人样本目录、私人状态目录、一次性管理员凭据文件。
 * 业务写入只走公开 API；生产数据库只读。既有用户资产、配置、服务和队列不直接修改。
 * 管理员凭据文件在 finally 精确删除；测试用户随机凭据保存在 0700 状态目录，任何令牌均不写日志。
 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash, randomBytes, randomUUID } from 'node:crypto';
import { chmodSync, constants, closeSync, existsSync, fstatSync, mkdirSync, openSync, readFileSync, unlinkSync, writeFileSync } from 'node:fs';
import { basename, isAbsolute, relative, resolve } from 'node:path';
import { setTimeout } from 'node:timers/promises';

const [intent, containerName, samplesDirectory, stateArgument, credentialFile] = process.argv.slice(2);
assert.equal(intent, '--production-upload-observation', 'Explicit production observation intent required');
assert.match(containerName ?? '', /^[a-zA-Z0-9_.-]+$/);
assert([samplesDirectory, stateArgument, credentialFile].every(value => value && isAbsolute(value)));
const state = resolve(stateArgument);
mkdirSync(state, { recursive: true, mode: 0o700 }); chmodSync(state, 0o700);
assert(resolve(credentialFile).startsWith(state + '/'), 'One-use credential must belong to this private state');
const manifest = JSON.parse(readFileSync(resolve(samplesDirectory, 'manifest.json')));
assert.equal(manifest.kind, 'private_authorized_content_samples');
assert.equal(manifest.samples.length, 5);
const previous = existsSync(resolve(state, 'ledger.json')) ? JSON.parse(readFileSync(resolve(state, 'ledger.json'))) : undefined;
const resuming = existsSync(resolve(state, 'test-account.json'));
if (resuming) assert(previous?.userID, 'Account creation outcome unknown; inspect existing intent before resuming');

/** docker 对固定参数 args 执行命令；options 仅提供只读 SQL 和不回显的环境凭据。 */
function docker(args, options = {}) { return execFileSync('docker', args, { encoding: 'utf8', maxBuffer: 4 * 1024 * 1024, ...options }); }
const api = JSON.parse(docker(['inspect', containerName]))[0];
const environment = Object.fromEntries(api.Config.Env.map(value => { const split = value.indexOf('='); return [value.slice(0, split), value.slice(split + 1)]; }));
const database = JSON.parse(docker(['inspect', environment.DB_HOSTNAME]))[0];
assert(Object.keys(database.NetworkSettings.Networks).some(name => name in api.NetworkSettings.Networks));
const publication = api.NetworkSettings.Ports?.['2283/tcp']?.find(value => value.HostPort);
assert(publication, 'Published production API endpoint required');
const base = 'http://127.0.0.1:' + publication.HostPort;
const records = previous?.records ?? [], uploads = previous?.uploads ?? [];
let adminToken, userToken, userID = previous?.userID, failure;
const runID = previous?.runID ?? 'content-observation-' + Date.now() + '-' + randomBytes(3).toString('hex');
const userCredentials = resuming ? JSON.parse(readFileSync(resolve(state, 'test-account.json'))) : { email: runID + '@example.invalid', password: randomBytes(24).toString('hex'), name: 'Content dedup test 2026-12-08', shouldChangePassword: false, quotaSizeInBytes: 33554432 };
assert.equal(userCredentials.email, runID + '@example.invalid');

/** save 持久化本次精确账号与上传资产，保留失败和未知结果，绝不自动重复创建账号。 */
function save() {
  writeFileSync(resolve(state, 'ledger.json'), JSON.stringify({ runID, userID, uploads, records }, null, 2), { mode: 0o600 });
}

/** sql 在生产只读事务中执行 statement 并解析 JSON；不构造会话、账号、索引或上传结果。 */
function sql(statement) {
  return JSON.parse(docker(['exec', '-i', '-e', 'PGPASSWORD', database.Id, 'psql', '-XAtq', '-v', 'ON_ERROR_STOP=1', '-U', environment.DB_USERNAME, '-d', environment.DB_DATABASE_NAME], {
    input: "BEGIN READ ONLY; SET LOCAL statement_timeout='10s';\n" + statement + '\nCOMMIT;\n', env: { ...process.env, PGPASSWORD: environment.DB_PASSWORD ?? '' },
  }).trim());
}

/** uuid 只接受实际 UUID value，返回供只读 SQL 使用的精确字面量。 */
function uuid(value) { assert.match(value, /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/i); return "'" + value + "'"; }

/** request 使用 token 发出 method/path；body 为 DTO 或表单，返回状态及 JSON/二进制。
 * 登录凭据和令牌不进入记录；管理员写入只有创建本轮测试账号，上传身份必须是该普通账号。
 */
async function request(label, method, path, token, body, binary = false) {
  const multipart = body instanceof FormData;
  const started = performance.now();
  const response = await fetch(base + path, { method, redirect: 'manual', signal: AbortSignal.timeout(45000),
    headers: { ...(token ? { Authorization: 'Bearer ' + token } : {}), ...(body !== undefined && !multipart ? { 'content-type': 'application/json' } : {}) },
    body: body === undefined ? undefined : multipart ? body : JSON.stringify(body) });
  const bytes = Buffer.from(await response.arrayBuffer());
  const value = binary ? bytes : bytes.length ? JSON.parse(bytes) : null;
  records.push({ label, method, path, status: response.status, milliseconds: performance.now() - started,
    ...(path === '/api/assets' && method === 'POST' ? { response: value } : {}) });
  save();
  assert(response.ok, label + ': HTTP ' + response.status);
  return { status: response.status, value };
}

/** hostPath 把容器中精确登记的 path 映射到该服务已有 bind mount，不猜测或修改任何挂载。 */
function hostPath(path) {
  const mount = api.Mounts.filter(value => value.Type === 'bind' && path.startsWith(value.Destination + '/'))
    .sort((a, b) => b.Destination.length - a.Destination.length)[0];
  assert(mount, 'Registered media bind mount required');
  const result = resolve(mount.Source, relative(mount.Destination, path));
  assert(result.startsWith(resolve(mount.Source) + '/')); return result;
}

/** fileEvidence 对 path 执行稳定只读校验，返回完整摘要和 inode 身份；不改写元数据或内容。 */
function fileEvidence(path) {
  const fd = openSync(path, constants.O_RDONLY | constants.O_NOFOLLOW);
  try {
    const before = fstatSync(fd, { bigint: true }); assert(before.isFile() && before.size <= 16777216n);
    const bytes = readFileSync(fd), after = fstatSync(fd, { bigint: true });
    const signature = [before.dev, before.ino, before.size, before.mtimeNs, before.ctimeNs].join(':');
    assert.equal(signature, [after.dev, after.ino, after.size, after.mtimeNs, after.ctimeNs].join(':'));
    return { sha256: createHash('sha256').update(bytes).digest('hex'), inode: before.dev + ':' + before.ino, size: bytes.length, signature };
  } finally { closeSync(fd); }
}

/** uploadedEvidence 在拥有同一媒体挂载的原 worker 内只读核验本轮账号文件，避免修改宿主 ACL。
 * path 必须位于已确认测试用户的上传目录；不接受任意用户、原片源或其他容器路径。
 */
function uploadedEvidence(path) {
  assert(path.startsWith('/data/upload/' + userID + '/'), 'Exact observation-user upload path required');
  assert.equal(containerName, 'immich_server', 'Configured production role required');
  const worker = JSON.parse(docker(['inspect', 'immich_worker']))[0];
  assert.equal(worker.Mounts.find(value => value.Destination === '/data')?.Source, api.Mounts.find(value => value.Destination === '/data')?.Source, 'API and worker media mounts differ');
  return JSON.parse(docker(['exec', 'immich_worker', 'node', '-e',
    "const fs=require('fs'),crypto=require('crypto'),p=process.argv[1],fd=fs.openSync(p,fs.constants.O_RDONLY|fs.constants.O_NOFOLLOW);try{const a=fs.fstatSync(fd,{bigint:true});if(!a.isFile()||a.size>16777216n)throw Error('Invalid sample file');const b=fs.readFileSync(fd),z=fs.fstatSync(fd,{bigint:true}),s=[a.dev,a.ino,a.size,a.mtimeNs,a.ctimeNs].join(':');if(s!==[z.dev,z.ino,z.size,z.mtimeNs,z.ctimeNs].join(':'))throw Error('Uploaded file changed');console.log(JSON.stringify({sha256:crypto.createHash('sha256').update(b).digest('hex'),inode:a.dev+':'+a.ino,size:b.length,signature:s}));}finally{fs.closeSync(fd)}", path]));
}

const sourceIDs = manifest.samples.map(value => uuid(value.sourceAssetID)).join(',');
const sourceBefore = sql(`SELECT json_agg(x ORDER BY id) FROM (SELECT id,"ownerId","originalPath","originalFileName","fileCreatedAt","fileModifiedAt","updateId",encode(checksum,'hex') AS checksum FROM asset WHERE id IN (${sourceIDs}) AND "ownerId"=${uuid(manifest.sourceOwnerID)} AND "deletedAt" IS NULL) x;`);
assert.equal(sourceBefore?.length, 5, 'Existing source assets must still be present');
for (const sample of manifest.samples) assert.equal(fileEvidence(sample.sourcePath).sha256, sample.sha256, 'Source file changed since sample preparation');

try {
  if (!resuming) {
    const credentials = JSON.parse(readFileSync(credentialFile));
    adminToken = (await request('administrator-login', 'POST', '/api/auth/login', undefined, credentials)).value.accessToken;
    const administrator = (await request('administrator-verify', 'GET', '/api/users/me', adminToken)).value;
    assert.equal(administrator.isAdmin, true);
    // 账号意图先落盘；创建响应丢失时保留凭据与标识，不能换名重建或猜测成功。
    writeFileSync(resolve(state, 'test-account.json'), JSON.stringify(userCredentials), { mode: 0o600, flag: 'wx' });
    const created = (await request('create-observation-user', 'POST', '/api/admin/users', adminToken, userCredentials)).value;
    userID = created.id; assert.equal(created.isAdmin, false); assert.notEqual(userID, manifest.sourceOwnerID); save();
  }
  userToken = (await request('observation-user-login', 'POST', '/api/auth/login', undefined, userCredentials)).value.accessToken;
  const own = (await request('observation-user-verify', 'GET', '/api/users/me', userToken)).value;
  assert.equal(own.id, userID); assert.equal(own.isAdmin, false);
  for (const sample of manifest.samples) {
    assert.equal(basename(sample.file), sample.file);
    const bytes = readFileSync(resolve(samplesDirectory, sample.file)); assert.equal(createHash('sha256').update(bytes).digest('hex'), sample.sha256);
    const original = sourceBefore.find(value => value.id === sample.sourceAssetID); assert(original);
    let result = uploads.find(value => value.format === sample.format);
    if (!result) {
      const precheck = (await request(sample.format + '-precheck', 'POST', '/api/assets/bulk-upload-check', userToken, { assets: [{ id: randomUUID(), checksum: sample.sha1 }] })).value;
      const form = new FormData();
      form.set('fileCreatedAt', new Date(original.fileCreatedAt).toISOString()); form.set('fileModifiedAt', new Date(original.fileModifiedAt).toISOString());
      form.set('assetData', new Blob([bytes]), original.originalFileName);
      const uploaded = await request(sample.format + '-upload', 'POST', '/api/assets', userToken, form);
      result = { format: sample.format, originalName: original.originalFileName, precheck: precheck.results[0].action, httpStatus: uploaded.status, uploadStatus: uploaded.value.status, id: uploaded.value.id };
      uploads.push(result); save();
    }
    const rows = sql(`SELECT coalesce(json_agg(x),'[]'::json) FROM (SELECT id,"ownerId","originalPath" AS path FROM asset WHERE id=${uuid(result.id)}) x;`);
    assert.equal(rows.length, 1); assert.equal(rows[0].ownerId, userID, 'Upload did not create or return the test user asset');
    assert.notEqual(result.id, sample.sourceAssetID);
    const target = uploadedEvidence(rows[0].path), source = fileEvidence(sample.sourcePath);
    assert.equal(target.sha256, sample.sha256); assert.equal(source.sha256, sample.sha256);
    Object.assign(result, { sourceAssetID: sample.sourceAssetID, sourcePath: sample.sourcePath, storedPath: hostPath(rows[0].path), sourceSHA256: source.sha256, uploadedSHA256: target.sha256, independentFileObject: target.inode !== source.inode }); save();
    const downloaded = (await request(sample.format + '-download', 'GET', '/api/assets/' + result.id + '/original', userToken, undefined, true)).value;
    assert.equal(createHash('sha256').update(downloaded).digest('hex'), sample.sha256); result.downloadVerified = true; save();
  }
  // 仅对本轮普通用户已上传的一份 JPEG 重放，观察同账号整文件判重；不修改或删除任何资产。
  const first = manifest.samples[0], original = sourceBefore.find(value => value.id === first.sourceAssetID);
  const retry = new FormData(); retry.set('fileCreatedAt', new Date(original.fileCreatedAt).toISOString()); retry.set('fileModifiedAt', new Date(original.fileModifiedAt).toISOString());
  retry.set('assetData', new Blob([readFileSync(resolve(samplesDirectory, first.file))]), original.originalFileName);
  const repeated = await request('same-user-exact-retry', 'POST', '/api/assets', userToken, retry);
  assert.equal(repeated.value.id, uploads[0].id); assert.equal(repeated.value.status, 'duplicate');
  const end = Date.now() + 45000;
  while (true) {
    const states = sql(`SELECT coalesce(json_agg(x),'[]'::json) FROM (SELECT "assetId",status FROM fork_asset_task_status WHERE "assetId" IN (${uploads.map(value => uuid(value.id)).join(',')}) AND "taskName"='metadata-extraction') x;`);
    for (const result of uploads) result.metadataState = states.find(value => value.assetId === result.id)?.status ?? 'unknown';
    save(); if (uploads.every(value => ['completed', 'failed'].includes(value.metadataState)) || Date.now() >= end) break; await setTimeout(500);
  }
} catch (error) { failure = { message: error.message }; }
finally {
  for (const token of [userToken, adminToken]) if (token) {
    try { await request('logout-observation-session', 'POST', '/api/auth/logout', token); } catch { failure ??= { message: 'Observation session logout failed' }; }
  }
  if (existsSync(credentialFile)) unlinkSync(credentialFile);
}
const sourceAfter = sql(`SELECT json_agg(x ORDER BY id) FROM (SELECT id,"ownerId","originalPath","originalFileName","fileCreatedAt","fileModifiedAt","updateId",encode(checksum,'hex') AS checksum FROM asset WHERE id IN (${sourceIDs}) AND "ownerId"=${uuid(manifest.sourceOwnerID)} AND "deletedAt" IS NULL) x;`);
const sourceFilesUnchanged = manifest.samples.every(sample => fileEvidence(sample.sourcePath).sha256 === sample.sha256);
const after = JSON.parse(docker(['inspect', containerName]))[0];
const summary = { kind: 'production_existing_content_upload_observation', success: !failure, userID, userName: userCredentials.name, userEmail: userCredentials.email,
  sourceFilesUnchanged, sourceAssetRowsUnchanged: JSON.stringify(sourceBefore) === JSON.stringify(sourceAfter),
  productionImageUnchanged: after.Image === api.Image && after.State.StartedAt === api.State.StartedAt,
  uploads: uploads.map(({ format, originalName, precheck, httpStatus, uploadStatus, id, independentFileObject, downloadVerified, metadataState }) => ({ format, originalName, precheck, httpStatus, uploadStatus, id, independentFileObject, downloadVerified, metadataState })),
  retainedForInspection: true, failure };
save(); writeFileSync(resolve(state, 'summary-' + Date.now() + '.json'), JSON.stringify(summary, null, 2), { mode: 0o600 });
writeFileSync(resolve(state, 'summary.json'), JSON.stringify(summary, null, 2), { mode: 0o600 });
console.log(JSON.stringify(summary, null, 2)); if (failure) process.exitCode = 1;
