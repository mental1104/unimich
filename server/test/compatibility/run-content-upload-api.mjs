/**
 * 用独立 HTTP 客户端重放授权真实样本的两用户上传、EXIF 版本、权限、下载及删除恢复。
 * 参数为所属隔离栈状态目录、私人样本目录、baseline|global|photo。photo 独立验证照片内容共享、视频原路径和全库未封存。baseline 只记录原存储行为；global 严格检查同步引用。
 * 业务操作只走 API；SQL 和文件读取仅核验结果。原始媒体、路径和凭据不进入仓库或标准输出。
 */
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { createHash, createHmac, randomBytes, randomUUID } from 'node:crypto';
import { chmodSync, existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { basename, isAbsolute, resolve } from 'node:path';
import { setTimeout } from 'node:timers/promises';

const [state, sampleFolder, requestedMode = 'global'] = process.argv.slice(2);
const photo = requestedMode === 'photo';
const legacy = requestedMode === 'legacy';
const backfill = requestedMode === 'backfill';
const mode = photo || legacy || backfill ? 'global' : requestedMode;
assert(isAbsolute(state ?? '') && isAbsolute(sampleFolder ?? ''), 'Absolute private stack and sample directories required');
assert(['baseline', 'global'].includes(mode), 'Unknown content acceptance mode');
const identity = JSON.parse(readFileSync(resolve(state, 'identity.json')));
assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(resolve(state)).digest('hex').slice(0, 10));

/** docker 以参数数组 args 调用 Docker；options 仅传输入数据，不使用 shell 展开私人值。 */
function docker(args, options = {}) { return execFileSync('docker', args, { encoding: 'utf8', maxBuffer: 8 * 1024 * 1024, ...options }); }

/** owned 校验 role 的镜像、无宿主端口、独占媒体卷和内部网络，返回容器检查结果。 */
function owned(role) {
  const result = JSON.parse(docker(['inspect', identity.project + '-' + role + '-1']))[0];
  assert.equal(result.Config.Labels['com.docker.compose.project'], identity.project);
  assert.equal(result.Image, identity[role === 'database' ? 'postgres' : role]);
  assert(result.Mounts.every(value => value.Type === 'volume' && value.Name.startsWith(identity.project + '_')));
  assert.equal(Object.keys(result.HostConfig.PortBindings ?? {}).length, 0);
  return result;
}
const api = owned('api'); owned('worker'); owned('database'); owned('redis');
const network = api.NetworkSettings.Networks[identity.project + '_default'];
assert(network?.IPAddress);
assert(JSON.parse(docker(['network', 'inspect', network.NetworkID]))[0].Internal);
let base = 'http://' + network.IPAddress + ':2283';
const runID = 'content-api-' + Date.now() + '-' + randomBytes(4).toString('hex');
const output = resolve(state, 'runs', runID);
mkdirSync(output, { recursive: true, mode: 0o700 }); chmodSync(output, 0o700);
const manifest = JSON.parse(readFileSync(resolve(sampleFolder, 'manifest.json')));
assert.equal(manifest.kind, 'private_authorized_content_samples');
const records = [], checks = [], users = [], capturedPaths = [];
let admin, failure, cleanup, inventoryWorker;

/** contentGate 仅切换本轮所属 API 的门禁，并等待其重建就绪；保存旧配置，生产与其他角色不动。 */
async function contentGate(enabled) {
  owned('api');
  const file = resolve(state, 'compose.json');
  const compose = JSON.parse(readFileSync(file)); assert.equal(compose.name, identity.project);
  writeFileSync(resolve(output, 'compose-before-' + enabled + '.json'), JSON.stringify(compose), { mode: 0o600 });
  compose.services.api.environment.IMMICH_FORK_CONTENT_STORAGE_ENABLED = enabled ? 'true' : 'false';
  writeFileSync(file, JSON.stringify(compose, null, 2), { mode: 0o600 });
  docker(['compose', '-p', identity.project, '-f', file, 'up', '-d', '--no-deps', '--force-recreate', 'api']);
  const current = owned('api'); base = 'http://' + current.NetworkSettings.Networks[identity.project + '_default'].IPAddress + ':2283';
  const end = Date.now() + 60000;
  while (true) {
    try { if ((await fetch(base + '/api/server/ping', { signal: AbortSignal.timeout(1000) })).ok) return; } catch {}
    assert(Date.now() < end, 'Owned API restart timeout'); await setTimeout(200);
  }
}

/** inventory 只在所属 worker 执行原生回填 CLI，返回不含路径/凭据的 JSON 运维回执。 */
function inventory(...args) {
  owned('worker'); return JSON.parse(docker(['exec', identity.project + '-worker-1', '/usr/local/bin/content-inventory', ...args]));
}

/** sampleBackfill 对已上传的五个旧存储样本执行暂停、入队、恢复和封存；不会计划全库范围。 */
async function sampleBackfill() {
  inventory('--pause');
  const plan = inventory('--enqueue', '5'); assert.equal(plan.Assets, 5); assert.equal(plan.Sample, true);
  inventoryWorker = spawn('docker', ['exec', identity.project + '-worker-1', '/usr/local/bin/content-inventory', '--worker'], { stdio: 'ignore' });
  await setTimeout(300);
  assert.equal(inventory('--status', plan.RunID).State, 'waiting-children');
  inventory('--resume');
  const end = Date.now() + 90000;
  while (inventory('--status', plan.RunID).State !== 'completed') {
    assert(Date.now() < end, 'Sample inventory DAG did not finish'); await setTimeout(300);
  }
  // 样本完成不能封存真实大库；本隔离库恰好只有这五个样本，显式全覆盖检查后才封存。
  inventory('--seal');
  checks.push({ label: 'legacy-sample-queue', assets: 5, pausedBeforeResume: true, dependencyRootCompleted: true, explicitCoverageSeal: true });
}

/** stopInventory 停止本隔离 worker 中精确 argv 的回填消费者；不停止元数据 worker 或删除队列。 */
function stopInventory() {
  if (!inventoryWorker) return;
  docker(['exec', identity.project + '-worker-1', 'node', '-e',
    "const fs=require('fs');for(const p of fs.readdirSync('/proc')){if(!/^\\d+$/.test(p))continue;try{const a=fs.readFileSync('/proc/'+p+'/cmdline','utf8').split('\\0');if(a[0]==='/usr/local/bin/content-inventory'&&a[1]==='--worker'&&a[2]==='')process.kill(Number(p),'SIGTERM')}catch{}}"]);
  inventoryWorker = undefined;
}

/** backfillLifecycle 只通过管理员接口调度真实 DAG；故障样本阻止开门，旧上传继续，处理后重试才自动封存。
 * actor 是本轮普通账号；消费者只在所属隔离栈启动，不访问生产或其他任务的卷。
 */
async function backfillLifecycle(actor) {
  const path = '/api/admin/fork/content-inventory';
  assert.equal(sql('SELECT count(*)::integer FROM asset;'), 0, 'Empty owned library required');
  await request('inventory-anonymous-denied', 'GET', path, 401, undefined, undefined, true);
  await request('inventory-user-denied', 'GET', path, 403, actor.token, undefined, true);
  await request('inventory-user-control-denied', 'PUT', path, 403, actor.token, { command: 'start' }, true);
  await request('inventory-invalid-command', 'PUT', path, 400, admin, { command: 'skip-errors' }, true);
  await request('inventory-unknown-field', 'PUT', path, 400, admin, { command: 'start', force: true }, true);
  const initial = await request('inventory-initial', 'GET', path, 200, admin);
  assert.equal(initial.sealed, false); assert.equal(initial.gateRequested, true); assert.equal(initial.gateReady, false);
  assert.equal((await request('pending-proof-disabled', 'GET', '/api/fork/content/capabilities', 200, actor.token)).enabled, false);
  const jpeg = manifest.samples.find(value => value.format === 'jpeg');
  const png = manifest.samples.find(value => value.format === 'png');
  const first = await upload('pending-old-upload', actor, readFileSync(resolve(sampleFolder, jpeg.file)), jpeg.file);
  await waitForWorker(first.id);
  const bad = await upload('pending-invalid-image', actor, Buffer.from([255, 216, 255, 225, 0, 15, 0]), 'invalid.jpg');
  assert.equal(sql('SELECT count(*)::integer FROM fork_asset_version;'), 0, 'Pending upload bypassed legacy storage');
  const started = await request('inventory-start', 'PUT', path, 200, admin, { command: 'start' });
  assert.match(started.queue.runId, /^[a-f0-9]{32}$/);
  await request('inventory-duplicate-start', 'PUT', path, 409, admin, { command: 'start' }, true);
  await request('inventory-pause', 'PUT', path, 200, admin, { command: 'pause' });
  const composeArgs = ['compose', '-p', identity.project, '-f', resolve(state, 'compose.json')];
  docker([...composeArgs, 'up', '-d', '--no-deps', 'content-index']);
  await setTimeout(400);
  const paused = await request('inventory-paused-progress', 'GET', path, 200, admin);
  assert.equal(paused.queue.paused, true); assert.equal(paused.ready, 0); assert.equal(paused.gateReady, false);
  await request('inventory-resume', 'PUT', path, 200, admin, { command: 'resume' });
  let progress, end = Date.now() + 60000;
  while (true) {
    progress = await request('inventory-await-failure', 'GET', path, 200, admin);
    if (progress.queue.counts.failed > 0) break;
    assert(Date.now() < end, 'Failed scan did not become observable'); await setTimeout(250);
  }
  assert.equal(progress.sealed, false); assert.equal(progress.gateReady, false); assert.equal(progress.failed, 1);
  const failed = progress.queue.jobs.find(job => job.state === 'failed'); assert(failed);
  assert.equal(failed.attempts, 3, 'Failed batch retries were unbounded or missing');
  const late = await upload('pending-late-upload', actor, readFileSync(resolve(sampleFolder, png.file)), png.file);
  await waitForWorker(late.id);
  await request('remove-owned-invalid-image', 'DELETE', '/api/assets', 204, actor.token, { ids: [bad.id], force: true });
  end = Date.now() + 60000;
  while (sql(`SELECT count(*)::integer FROM asset WHERE id=${uuid(bad.id)};`)) { assert(Date.now() < end); await setTimeout(200); }
  await request('inventory-retry-original-batch', 'PUT', path, 200, admin, { command: 'retry', jobId: failed.id });
  end = Date.now() + 60000;
  while (true) {
    progress = await request('inventory-await-seal', 'GET', path, 200, admin);
    if (progress.gateReady) break;
    assert(Date.now() < end, 'Verified DAG did not automatically enable gate'); await setTimeout(250);
  }
  assert.equal(progress.pending, 0); assert.equal(progress.failed, 0); assert.equal(progress.ready, 2);
  assert.equal((await request('proof-auto-enabled', 'GET', '/api/fork/content/capabilities', 200, actor.token)).enabled, true);
  await download('backfill-kept-old-original', actor, first.id, readFileSync(resolve(sampleFolder, jpeg.file)));
  await request('remove-owned-backfill-seeds', 'DELETE', '/api/assets', 204, actor.token, { ids: [first.id, late.id], force: true });
  end = Date.now() + 60000;
  while (sql('SELECT count(*)::integer FROM asset;')) { assert(Date.now() < end); await setTimeout(200); }
  docker([...composeArgs, 'stop', 'content-index']);
  checks.push({ label: 'admin-backfill-lifecycle', pendingUploadsPreserved: true, pausedBeforeRead: true, failedBatchBlockedGate: true, retriesBounded: 3, automaticActivationWithoutRestart: true });
}

/** save 把当前脱敏 HTTP 观察写入本轮私人目录，失败或中断后仍可复核已完成请求。 */
function save() {
  writeFileSync(resolve(output, 'http.json'), JSON.stringify(records, null, 2), { mode: 0o600 });
  writeFileSync(resolve(output, 'ledger.json'), JSON.stringify({ users, originalPaths: [...new Set(capturedPaths)] }), { mode: 0o600 });
}

/** sql 只读访问所属测试库并返回 JSON；业务状态从不通过此函数构造或修改。 */
function sql(statement) {
  return JSON.parse(docker(['exec', '-i', identity.project + '-database-1', 'psql', '-XAtq', '-v', 'ON_ERROR_STOP=1', '-U', 'postgres', '-d', 'immich'], {
    input: 'BEGIN READ ONLY;\n' + statement + '\nCOMMIT;\n',
  }).trim());
}

/** unsealOwnedEmptyInventory 仅为本轮独占空测试库设置未封存状态，核对容器/卷和空库后才写。
 * 不接受 SQL 参数，不修改资产或生产设置；用于证明照片能力不依赖全库 ready。
 */
function unsealOwnedEmptyInventory() {
  assert(photo); owned('database'); owned('api');
  assert.equal(sql('SELECT count(*)::integer FROM asset;'), 0);
  docker(['exec', '-i', identity.project + '-database-1', 'psql', '-XAtq', '-v', 'ON_ERROR_STOP=1', '-U', 'postgres', '-d', 'immich'], {
    input: 'BEGIN; LOCK TABLE asset IN SHARE MODE; DO $$ BEGIN IF EXISTS(SELECT 1 FROM asset) THEN RAISE EXCEPTION \'Owned empty library required\'; END IF; END $$; UPDATE fork_content_catalog SET ready=false,"verifiedAt"=NULL WHERE "fingerprintVersion"=1; COMMIT;'
  });
}

/** uuid 校验 value 是实际 API UUID，返回安全的 SQL 字面量，仅供独立只读结果核验。 */
function uuid(value) { assert.match(value, /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/i); return "'" + value + "'"; }

/** literal 转义测试程序生成的字符串 value，仅用于只读证据断言，不接受客户端 SQL。 */
function literal(value) { return "'" + value.replaceAll("'", "''") + "'"; }

/** request 发送 label 对应的 method/path，expected 限定状态；token 仅在请求头中使用。
 * body 为 JSON、FormData 或 undefined；binary 为真时返回原始字节。证据不记录请求正文、令牌或媒体内容。
 */
async function request(label, method, path, expected, token, body, binary = false, extraHeaders = {}) {
  const multipart = body instanceof FormData;
  const started = performance.now();
  const response = await fetch(base + path, { method, redirect: 'manual',
    headers: { ...(token ? { Authorization: 'Bearer ' + token } : {}), ...(body !== undefined && !multipart ? { 'content-type': 'application/json' } : {}), ...extraHeaders },
    body: body === undefined ? undefined : multipart ? body : JSON.stringify(body), signal: AbortSignal.timeout(60000) });
  const bytes = Buffer.from(await response.arrayBuffer());
  const decoded = binary ? undefined : bytes.length ? JSON.parse(bytes) : null;
  records.push({ label, method, path, status: response.status, expected, milliseconds: performance.now() - started,
    bytes: bytes.length, sha256: digest(bytes), contentRange: response.headers.get('content-range'), passed: Array.isArray(expected) ? expected.includes(response.status) : response.status === expected,
    ...(decoded?.id ? { resourceID: decoded.id } : {}),
    ...(path === '/api/assets' && method === 'POST' ? { uploadResponse: decoded } : {}) });
  save();
  assert(Array.isArray(expected) ? expected.includes(response.status) : response.status === expected, label + ': unexpected HTTP status');
  return binary ? bytes : decoded;
}

/** digest 返回只读 bytes 的完整 SHA-256；作为独立下载与样本完整性核验。 */
function digest(bytes) { return createHash('sha256').update(bytes).digest('hex'); }

/** waitForWorker 核验去重响应之后元数据和两个缩略图真实生成；不把后台完成作为去重成功条件。 */
async function waitForWorker(id) {
  const end = Date.now() + 90000;
  while (true) {
    const ready = sql(`SELECT to_json(EXISTS(SELECT 1 FROM fork_asset_task_status WHERE "assetId"=${uuid(id)} AND "taskName"='metadata-extraction' AND status='completed') AND (SELECT count(*) FROM asset_file WHERE "assetId"=${uuid(id)} AND type IN ('preview','thumbnail') AND NOT "isEdited")=2);`);
    if (ready) return;
    assert(Date.now() < end, 'Metadata or thumbnail processing did not complete');
    await setTimeout(300);
  }
}

/** upload 以真实 multipart 上传 bytes；filename 为匿名样本名，actor 只包含测试账号身份。 */
async function upload(label, actor, bytes, filename, status = 201) {
  const form = new FormData();
  form.set('fileCreatedAt', '1970-01-02T00:00:00.000Z'); form.set('fileModifiedAt', '1970-01-02T00:00:00.000Z');
  form.set('assetData', new Blob([bytes]), filename);
  return request(label, 'POST', '/api/assets', status, actor.token, form);
}

/** prove 实际读取完整 bytes 计算新鲜挑战的 HMAC；known 表示测试是否预期创建本人资产。
 * wrong 为真时只证明持有摘要，必须走与未知文件一致的普通上传回退。
 */
async function prove(label, actor, bytes, filename, known, wrong = false) {
  const challenge = await request(label + '-issue', 'POST', '/api/fork/content/challenges', 201, actor.token,
    { sha256: digest(bytes), size: bytes.length, filename });
  assert.equal(challenge.algorithm, 'hmac-sha256-file-v1');
  const proof = createHmac('sha256', Buffer.from(challenge.nonce, 'base64')).update(wrong ? Buffer.from(digest(bytes), 'hex') : bytes).digest('hex');
  const body = { proof, fileCreatedAt: '1970-01-02T00:00:00.000Z', fileModifiedAt: '1970-01-02T00:00:00.000Z' };
  const response = await request(label + '-complete', 'POST', '/api/fork/content/challenges/' + challenge.id + '/complete', known ? 201 : 200, actor.token, body);
  if (!known) { assert.deepEqual(response, { status: 'upload-required' }); return; }
  assert.equal(response.status, 'created');
  const replay = await request(label + '-replay', 'POST', '/api/fork/content/challenges/' + challenge.id + '/complete', 200, actor.token, body);
  assert.deepEqual(replay, { status: 'upload-required' });
  return response;
}

/** download 通过原 Immich 原片接口读取 id，并与 expected 完整字节比较；不读取内部恢复实现。 */
async function download(label, actor, id, expected) {
  const bytes = await request(label, 'GET', '/api/assets/' + id + '/original', 200, actor.token, undefined, true);
  assert.equal(digest(bytes), digest(expected), label + ': original digest differs'); assert.equal(bytes.length, expected.length);
}

/** synchronize 通过公开 JSONL 同步核验 actor 的 expected 版本摘要和 forbidden 跨用户资产隔离。
 * expected 为资产 ID/SHA-1 十六进制对；只在内存解析同步正文，私人元数据不写证据。
 */
async function synchronize(label, actor, expected, forbidden = []) {
  const bytes = await request(label, 'POST', '/api/sync/stream', 200, actor.token, { types: ['AssetsV2'] }, true);
  const frames = bytes.toString().trim().split('\n').filter(Boolean).map(value => JSON.parse(value));
  assert.equal(frames.at(-1).type, 'SyncCompleteV1');
  const assets = frames.filter(value => value.type === 'AssetV2').map(value => value.data);
  assert(assets.every(value => value.ownerId === actor.id));
  for (const [id, sha1] of expected) {
    const asset = assets.find(value => value.id === id); assert(asset, 'Uploaded version missing from synchronization');
    assert.equal(asset.checksum, Buffer.from(sha1, 'hex').toString('base64'), 'Synchronization substituted the shared body checksum');
  }
  assert(!assets.some(value => forbidden.includes(value.id)), 'Foreign or deleted asset leaked into synchronization');
}

/** displayDates 核对 actor 的 id 在详情和时间线输出相同毫秒UTC日期，防止客户端把同一UUID显示为两项。
 * 两次GET都在已核验的独占栈；label仅记录格式，不记录私人拍摄时间。
 */
async function displayDates(label, actor, id) {
  const detail = await request(label+'-display-detail','GET','/api/assets/'+id,200,actor.token);
  const month = (detail.localDateTime ?? detail.fileCreatedAt).slice(0,7)+'-01T00:00:00.000Z';
  const bucket = await request(label+'-display-bucket','GET','/api/timeline/bucket?timeBucket='+encodeURIComponent(month),200,actor.token);
  const index = bucket.id.indexOf(id); assert(index >= 0,'Uploaded asset missing from timeline');
  assert.equal(bucket.createdAt[index],detail.createdAt,'Display revision date precision differs');
  assert.equal(bucket.fileCreatedAt[index],detail.fileCreatedAt,'Capture date format differs');
  checks.push({label:label+'-display-date-consistency',sameRemoteID:true,sameMillisecondUTC:true});
}

/** immediateEvidence 在上传响应后立即核验两个用户独立资产及底层内容，禁止等待后台补做引用。
 * ids 为同一本体的版本资产；global 必须只有一个 ready 内容对象，每条 current 引用的原文件摘要独立保留。
 */
function immediateEvidence(label, ids, video = false) {
  const list = ids.map(uuid).join(',');
  const assets = sql(`SELECT coalesce(json_agg(x),'[]'::json) FROM (SELECT id,"ownerId", "originalPath" AS path FROM asset WHERE id IN (${list})) x;`);
  assert.equal(assets.length, ids.length);
  capturedPaths.push(...assets.map(value => value.path));
  if (mode === 'global' && !(photo && video)) {
    const versions = sql(`SELECT coalesce(json_agg(x),'[]'::json) FROM (SELECT v."assetId",v."contentId",encode(v."fileSHA256",'hex') AS sha256,o.state,o.path FROM fork_asset_version v JOIN fork_content_object o ON o.id=v."contentId" WHERE v.current AND v."assetId" IN (${list})) x;`);
    assert.equal(versions.length, ids.length, 'Upload returned before version references were committed');
    assert.equal(new Set(versions.map(value => value.contentId)).size, 1, 'Duplicate body stored as multiple content objects');
    assert(versions.every(value => value.state === 'ready'));
    capturedPaths.push(...versions.map(value => value.path));
    checks.push({ label, mode, assets: ids.length, contentObjects: 1, referencesCommittedBeforeResponse: true });
  } else {
    if (photo && video) assert.equal(sql(`SELECT count(*)::integer FROM fork_asset_version WHERE current AND "assetId" IN (${list});`), 0, 'Video entered photo content storage');
    assert(assets.every(value => value.path.startsWith('/data/')), 'Unexpected owned original path');
    const files = JSON.parse(docker(['exec', identity.project + '-worker-1', 'node', '-e',
      "const fs=require('fs');console.log(JSON.stringify(process.argv.slice(1).map(p=>{const s=fs.statSync(p);return{inode:s.dev+':'+s.ino,size:s.size}})))", ...assets.map(value => value.path)]));
    checks.push({ label, mode, assets: ids.length, distinctOriginalPaths: new Set(assets.map(value => value.path)).size,
      independentFileObjects: new Set(files.map(value => value.inode)).size, globalDeduplicationVerified: false });
  }
}

/** variant 只在所属 worker 的临时目录改写样本副本的 EXIF/XMP，原私人样本与生产文件均只读。
 * sample 指向已验证清单项；返回完整修改版字节和独立 ExifTool 图像摘要一致性证据。
 */
function variant(sample) {
  const worker = identity.project + '-worker-1';
  const folder = '/tmp/' + runID;
  const target = folder + '/' + sample.file;
  docker(['exec', worker, 'node', '-e', "require('fs').mkdirSync(process.argv[1],{recursive:true,mode:448})", folder]);
  docker(['cp', resolve(sampleFolder, sample.file), worker + ':' + target]);
  const tool = docker(['exec', '-w', '/usr/src/app/server', worker, 'node', '-e', "const r=require('module').createRequire(require.resolve('exiftool-vendored'));process.stdout.write(r('exiftool-vendored.pl')); "]).trim();
  const inspect = ['exec', worker, '/usr/bin/perl', tool, '-j', '-api', 'ImageHashType=SHA256', '-ImageDataHash', target];
  const before = JSON.parse(docker(inspect))[0].ImageDataHash;
  assert.match(before ?? '', /^[a-f0-9]{64}$/i);
  docker(['exec', worker, '/usr/bin/perl', tool, '-overwrite_original', '-EXIF:DateTimeOriginal=1970:01:03 00:00:00', '-XMP-dc:Description=' + runID, target]);
  const after = JSON.parse(docker(inspect))[0].ImageDataHash;
  assert.equal(after, before, 'EXIF fixture changed encoded image content');
  const destination = resolve(output, 'exif-' + sample.file);
  docker(['cp', worker + ':' + target, destination]); chmodSync(destination, 0o600);
  const bytes = readFileSync(destination);
  assert.notEqual(digest(bytes), sample.sha256, 'EXIF fixture did not change full-file identity');
  return { bytes, imageHashUnchanged: true };
}

/** pixelVariant 在所属 worker 对私人副本缩小像素，生成与元数据变体不同的内容本体；不覆盖样本。 */
function pixelVariant(sample) {
  const worker = identity.project + '-worker-1';
  const folder = '/tmp/' + runID;
  const target = folder + '/pixels.jpg';
  docker(['exec', worker, 'node', '-e', "require('fs').mkdirSync(process.argv[1],{recursive:true,mode:448})", folder]);
  docker(['cp', resolve(sampleFolder,sample.file), worker + ':' + folder + '/' + sample.file]);
  docker(['exec', '-w', '/usr/src/app/server', worker, 'node', '-e',
    "require('sharp')(process.argv[1]).resize(32,32,{fit:'inside'}).jpeg().toFile(process.argv[2]).catch(()=>process.exit(1))",
    folder + '/' + sample.file, target]);
  const outputFile = resolve(output, 'pixels.jpg'); docker(['cp', worker + ':' + target, outputFile]); chmodSync(outputFile, 0o600);
  return readFileSync(outputFile);
}

try {
  // 仅等待所属 API 就绪；读不到自身服务时不借用生产 API 或其他任务的隔离栈。
  const readyEnd = Date.now() + 60000;
  while (true) {
    try { const response = await fetch(base + '/api/server/ping', { signal: AbortSignal.timeout(2000) }); if (response.ok) break; } catch {}
    assert(Date.now() < readyEnd, 'Owned API did not become ready'); await setTimeout(250);
  }
  const adminFile = resolve(state, 'admin.json');
  const credentials = existsSync(adminFile) ? JSON.parse(readFileSync(adminFile)) : { email: 'content-admin@example.invalid', name: 'Content API test admin', password: randomBytes(24).toString('hex') };
  if (!existsSync(adminFile)) {
    await request('signup-admin', 'POST', '/api/auth/admin-sign-up', 201, undefined, credentials);
    writeFileSync(adminFile, JSON.stringify(credentials), { mode: 0o600, flag: 'wx' });
  }
  admin = (await request('login-admin', 'POST', '/api/auth/login', 201, undefined, credentials)).accessToken;
  const actors = [];
  for (const name of mode === 'global' ? ['A', 'B', 'C'] : ['A', 'B']) {
    const account = { email: runID + '-' + name + '@example.invalid', name: 'Content fixture ' + name, password: randomBytes(24).toString('hex'), shouldChangePassword: false };
    const user = await request('create-' + name, 'POST', '/api/admin/users', 201, admin, account);
    users.push(user.id);
    const login = await request('login-' + name, 'POST', '/api/auth/login', 201, undefined, account);
    actors.push({ id: user.id, token: login.accessToken });
  }
  const [a, b, c] = actors;
  if (backfill) await backfillLifecycle(a);
  if (mode === 'global') {
    // 同一 HTTP 候选必须同时保留账号同步租约与内容协议；争用者不能续租或释放原持有者。
    const holder = randomUUID(), contender = randomUUID();
    /** lease 使用 actor 的 token 执行 action，断言 held；label 只写脱敏证据，失败立即终止本轮。 */
    const lease = async (label, actor, token, action, held) => {
      const result = await request(label, 'POST', '/api/fork/backup-sync/lease', 200, actor.token, { token, action });
      assert.deepEqual(result, { held, ttlSeconds: 180 });
    };
    await lease('lease-holder-acquire', a, holder, 'acquire', true);
    await lease('lease-contender-denied', a, contender, 'acquire', false);
    await lease('lease-foreign-release', a, contender, 'release', false);
    await lease('lease-holder-renew', a, holder, 'renew', true);
    await lease('lease-other-account', b, contender, 'acquire', true);
    await lease('lease-other-account-release', b, contender, 'release', false);
    await lease('lease-holder-release', a, holder, 'release', false);
    await lease('lease-expired-renew-denied', a, holder, 'renew', false);
  }
  if (photo) {
    const gateEnv = api.Config.Env;
    assert(gateEnv.includes('IMMICH_FORK_CONTENT_PHOTO_UPLOAD_ENABLED=true'), 'Owned photo gate required');
    assert(gateEnv.includes('IMMICH_FORK_CONTENT_STORAGE_ENABLED=true'), 'Owned content storage required');
    assert.equal(sql('SELECT count(*)::integer FROM asset;'), 0, 'Empty owned library required');
    unsealOwnedEmptyInventory();
    // 先制造一个旧存储照片：门禁关闭时进入原路径；再启用照片模式，验证缺证据失败而视频继续。
    await contentGate(false);
    const oldSample = manifest.samples.find(value => value.format === 'png');
    const oldBytes = readFileSync(resolve(sampleFolder, oldSample.file));
    const oldPhoto = await upload('photo-legacy-seed', c, oldBytes, oldSample.file);
    await waitForWorker(oldPhoto.id);
    const oldPath = sql(`SELECT to_json("originalPath") FROM asset WHERE id=${uuid(oldPhoto.id)};`);
    capturedPaths.push(oldPath);
    await contentGate(true);
    const blocked = manifest.samples.find(value => value.format === 'jpeg');
    await upload('photo-incomplete-rejected', b, readFileSync(resolve(sampleFolder, blocked.file)), blocked.file, 503);
    const movie = manifest.samples.find(value => value.format === 'mp4');
    const oldVideo = await upload('photo-incomplete-video-continues', c, readFileSync(resolve(sampleFolder, movie.file)), movie.file);
    immediateEvidence('video-bypasses-incomplete-photo-gate', [oldVideo.id], true);
    await waitForWorker(oldVideo.id);
    // 单照片维护入口只生成真实索引；不封存全库、不触碰视频任务。
    const refreshRaw = docker(['exec', identity.project + '-api-1', '/content-inventory', '--refresh-photo', oldPhoto.id]);
    writeFileSync(resolve(output,'single-photo-refresh.json'), refreshRaw, {mode: 0o600});
    const refresh = JSON.parse(refreshRaw);
    assert.equal(refresh.Verified, 1);
    assert.equal(sql('SELECT to_json(ready) FROM fork_content_catalog WHERE "fingerprintVersion"=1;'), false);
    checks.push({label: 'photo-scope-fails-closed', failedPhotoBlocksPhotos: true, videoUploadContinues: true, globalSealed: false});
    // 同一账号同时首传同一合成编辑版，验证只有一次创建，其他请求返回本人同一个资产。
    const concurrentBytes = pixelVariant(manifest.samples.find(value => value.format === 'jpeg'));
    const results = await Promise.all(Array.from({length: 4}, (_, i) => upload('photo-concurrent-' + i, a, concurrentBytes, 'concurrent.jpg', [200, 201])));
    assert.equal(results.filter(value => value.status === 'created').length, 1);
    assert.equal(results.filter(value => value.status === 'duplicate').length, 3);
    assert.equal(new Set(results.map(value => value.id)).size, 1);
    immediateEvidence('photo-concurrent-atomic', [results[0].id]);
    await waitForWorker(results[0].id);
    await download('photo-concurrent-original', a, results[0].id, concurrentBytes);
  }
  const seeded = new Map();
  if (legacy) {
    assert.equal(sql('SELECT count(*)::integer FROM asset;'), 0, 'Empty owned media library required for legacy sample plan');
    await contentGate(false);
    for (const sample of manifest.samples) {
      const first = await upload(sample.format + '-legacy-A-created', a, readFileSync(resolve(sampleFolder, sample.file)), sample.file);
      seeded.set(sample.file, first); await waitForWorker(first.id);
    }
    assert.equal(sql('SELECT count(*)::integer FROM fork_asset_version;'), 0, 'Legacy seed unexpectedly used global content');
    await sampleBackfill(); stopInventory();
    await contentGate(true);
  }
  if (mode === 'global') {
    const caps = await request('content-capabilities', 'GET', '/api/fork/content/capabilities', 200, c.token);
    assert.equal(caps.enabled, !photo); assert.equal(caps.protocol, 1);
    await request('content-capabilities-denied', 'GET', '/api/fork/content/capabilities', 401, undefined, undefined, true);
    if (!photo) await prove('proof-unknown', c, randomBytes(4096), 'unknown.jpg', false);
  }
  for (const sample of manifest.samples) {
    assert.equal(basename(sample.file), sample.file, 'Unexpected sample path');
    const bytes = readFileSync(resolve(sampleFolder, sample.file));
    assert.equal(digest(bytes), sample.sha256); assert.equal(bytes.length, sample.bytes);
    const first = seeded.get(sample.file) ?? await upload(sample.format + '-A-created', a, bytes, sample.file);
    assert.equal(first.status, 'created');
    if (mode === 'global' && !photo) {
      if (sample.format === 'jpeg') await prove('proof-hash-only', c, bytes, sample.file, false, true);
      const proven = await prove(sample.format + '-C-possession', c, bytes, sample.file, true);
      assert.notEqual(proven.id, first.id);
      immediateEvidence(sample.format + '-proof-at-response', [first.id, proven.id]);
      await waitForWorker(proven.id);
      await download(sample.format + '-C-proof-original', c, proven.id, bytes);
    }
    const duplicate = await upload(sample.format + '-A-retry', a, bytes, 'retry-' + sample.file, 200);
    assert.deepEqual(duplicate, { id: first.id, status: 'duplicate' });
    const nonce = randomUUID();
    const before = await request(sample.format + '-B-precheck', 'POST', '/api/assets/bulk-upload-check', 200, b.token, { assets: [{ id: nonce, checksum: sample.sha1 }] });
    assert.equal(before.results[0].action, 'accept');
    const second = await upload(sample.format + '-B-created', b, bytes, sample.file);
    assert.equal(second.status, 'created'); assert.notEqual(first.id, second.id);
    immediateEvidence(sample.format + '-cross-user-at-response', [first.id, second.id], sample.format === 'mp4');
    await Promise.all([waitForWorker(first.id), waitForWorker(second.id)]);
    await displayDates(sample.format, a, first.id);
    await download(sample.format + '-A-original', a, first.id, bytes);
    await download(sample.format + '-B-original', b, second.id, bytes);
    await request(sample.format + '-B-denied-A-original', 'GET', '/api/assets/' + first.id + '/original', 404, b.token, undefined, true);
    const range = await request(sample.format + '-B-range', 'GET', '/api/assets/' + second.id + '/original', 206, b.token, undefined, true, { Range: 'bytes=5-36' });
    assert.deepEqual(range, bytes.subarray(5, 37));
    const after = await request(sample.format + '-B-precheck-after', 'POST', '/api/assets/bulk-upload-check', 200, b.token, { assets: [{ id: nonce, checksum: sample.sha1 }] });
    assert.equal(after.results[0].action, 'reject'); assert.equal(after.results[0].assetId, second.id);
    await synchronize(sample.format + '-A-sync', a, [[first.id, sample.sha1]], [second.id]);
    await synchronize(sample.format + '-B-sync', b, [[second.id, sample.sha1]], [first.id]);
    if (['jpeg', 'png', 'heic'].includes(sample.format) && !sample.wholeFileFallback) {
      const changed = variant(sample);
      const third = await upload(sample.format + '-B-EXIF-created', b, changed.bytes, 'exif-' + sample.file);
      immediateEvidence(sample.format + '-EXIF-at-response', [first.id, second.id, third.id]);
      await waitForWorker(third.id);
      assert.equal(sql(`SELECT to_json(description=${literal(runID)}) FROM asset_exif WHERE "assetId"=${uuid(third.id)};`), true,
        'Metadata worker read the representative EXIF instead of this version');
      await download(sample.format + '-EXIF-original', b, third.id, changed.bytes);
      await download(sample.format + '-EXIF-preserves-A', a, first.id, bytes);
      await synchronize(sample.format + '-EXIF-sync', b, [[second.id, sample.sha1], [third.id, createHash('sha1').update(changed.bytes).digest('hex')]], [first.id]);
      checks.push({ label: sample.format + '-EXIF-independent-version', imageHashUnchanged: changed.imageHashUnchanged, fullFileHashDifferent: true });
      if (mode === 'global' && sample.format === 'jpeg') {
        const pixels = pixelVariant(sample);
        const edited = await upload('pixel-change-created', b, pixels, 'pixels.jpg');
        const versions = sql(`SELECT json_agg("contentId") FROM fork_asset_version WHERE current AND "assetId" IN (${uuid(first.id)},${uuid(edited.id)});`);
        assert.equal(new Set(versions).size, 2, 'Pixel change overwrote or reused the shared original body');
        await waitForWorker(edited.id);
        await download('pixel-change-own-original', b, edited.id, pixels);
        await download('pixel-change-source-preserved', a, first.id, bytes);
        checks.push({ label: 'pixel-change-independent-content', contentObjects: 2, sourceBytesPreserved: true });
      }
    }
    await request(sample.format + '-A-trash', 'DELETE', '/api/assets', 204, a.token, { ids: [first.id] });
    await download(sample.format + '-B-after-A-trash', b, second.id, bytes);
    await request(sample.format + '-A-restore', 'POST', '/api/trash/restore/assets', 200, a.token, { ids: [first.id] });
    await download(sample.format + '-A-restored', a, first.id, bytes);
    await request(sample.format + '-A-force-delete', 'DELETE', '/api/assets', 204, a.token, { ids: [first.id], force: true });
    const deletionEnd = Date.now() + 60000;
    while (sql(`SELECT count(*)::integer FROM asset WHERE id=${uuid(first.id)};`) !== 0) {
      assert(Date.now() < deletionEnd, 'Owned asset deletion did not finish'); await setTimeout(250);
    }
    await download(sample.format + '-B-after-A-deleted', b, second.id, bytes);
    await synchronize(sample.format + '-B-sync-after-A-deleted', b, [[second.id, sample.sha1]], [first.id]);
  }
  if (photo) assert.equal(sql('SELECT to_json(ready) FROM fork_content_catalog WHERE "fingerprintVersion"=1;'), false, 'Photo gate sealed whole library');
} catch (error) { failure = { message: error.message, stack: error.stack }; }
finally {
  try {
    stopInventory();
    if (legacy) await contentGate(true);
    if (admin) for (const id of users) await request('cleanup-user', 'DELETE', '/api/admin/users/' + id, 200, admin, { force: true });
    if (users.length) {
      const ids = users.map(uuid).join(','); const end = Date.now() + 90000;
      while (sql(`SELECT count(*)::integer FROM "user" WHERE id IN (${ids});`) !== 0) { assert(Date.now() < end, 'Owned user cleanup did not finish'); await setTimeout(300); }
      assert.equal(sql(`SELECT count(*)::integer FROM asset WHERE "ownerId" IN (${ids});`), 0);
    }
    const paths = [...new Set(capturedPaths)];
    assert(paths.every(value => value.startsWith('/data/')), 'Owned media paths required for cleanup verification');
    const fileEnd = Date.now() + 60000;
    while (true) {
      const remaining = Number(docker(['exec', identity.project + '-worker-1', 'node', '-e',
        "const fs=require('fs');console.log(process.argv.slice(1).filter(p=>fs.existsSync(p)).length)", ...paths]).trim());
      if (remaining === 0) break;
      assert(Date.now() < fileEnd, 'Owned original files were not reclaimed'); await setTimeout(300);
    }
    docker(['exec', identity.project + '-worker-1', 'node', '-e', "const p=process.argv[1];if(!/^\\/tmp\\/content-api-[a-z0-9-]+$/.test(p))throw Error('Invalid owned path');require('fs').rmSync(p,{recursive:true,force:true})", '/tmp/' + runID]);
    cleanup = { remainingTestUsers: 0, remainingTestAssets: 0, remainingCapturedOriginals: 0, sourceAccountMutations: 0 };
  } catch (error) { cleanup = { failed: true }; failure ??= { message: error.message }; }
  const summary = { kind: 'content_real_samples_http', mode, legacySeeded: legacy, backfillLifecycle: backfill, apiImage: identity.api, workerImage: identity.worker,
    passed: !failure, globalDeduplicationVerified: mode === 'global' && !photo && !failure, photoDeduplicationVerified: photo && !failure, requests: records.length,
    formats: manifest.samples.map(value => value.format), checks, failure, cleanup,
    scope: 'Upload/retry/precheck/possession proof/download/Range/permissions/EXIF/pixel variant/AssetV2 synchronization/trash/restore/delete; no delta-ack or in-place editor revision acceptance', evidence: output };
  save(); writeFileSync(resolve(output, 'summary.json'), JSON.stringify(summary, null, 2), { mode: 0o600 });
  console.log(JSON.stringify(summary, null, 2));
  if (failure) process.exitCode = 1;
}
