/** 通过独立HTTP客户端验证取消传输、真实SIGTERM和再次启动；只处理本轮1970隔离文件和账号。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import http from 'node:http';
import { createHash, randomBytes, randomUUID } from 'node:crypto';
import { execFileSync, spawnSync } from 'node:child_process';

const states = process.argv.slice(2);
assert(states.length >= 1 && states.length <= 2 && states.every(value => value.startsWith('/')));
const runID = 'lifecycle1970-' + Date.now() + '-' + randomBytes(3).toString('hex');
const assetID = randomUUID(), results = [];
for (const state of states) {
  const identity = JSON.parse(fs.readFileSync(state + '/identity.json'));
  assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(state).digest('hex').slice(0, 10));
  const output = state + '/runs/' + runID;
  fs.mkdirSync(output, { recursive: true, mode: 0o700 });
  let base, admin, user, token, fixture, failure, cleanup, generation = 0;
  const observations = {}, secrets = [];
  /** inspect 只接受当前project拥有的角色，不从用户输入接收任意容器名。 */
  function inspect(role) {
    const container = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-' + role + '-1']))[0];
    assert.equal(container.Config.Labels['com.docker.compose.project'], identity.project);
    assert.equal(container.Image, identity[role === 'database' ? 'postgres' : role]);
    assert(container.Mounts.every(mount => mount.Type === 'volume' && mount.Name.startsWith(identity.project + '_')));
    return container;
  }
  const initialAPI = inspect('api'), worker = inspect('worker');
  inspect('database');
  assert.equal(initialAPI.HostConfig.RestartPolicy.Name, 'no');
  const network = identity.project + '_default';
  assert(JSON.parse(execFileSync('docker', ['network', 'inspect', network]))[0].Internal);
  /** address 从本轮API读取当前实际地址；不发布端口，不访问生产域名。 */
  function address() { base = 'http://' + inspect('api').NetworkSettings.Networks[network].IPAddress + ':2283'; }
  /** sql 只访问已经核验的专属数据库；写入限制当前owner/asset，其他用途只读。 */
  function sql(query) { return execFileSync('docker', ['exec', '-i', identity.project + '-database-1', 'psql', '-XAtq', '-U', 'postgres', '-d', 'immich', '-v', 'ON_ERROR_STOP=1'], { input: query, encoding: 'utf8' }).trim(); }
  /** quote 编码本轮合成ID和路径，不用于凭据或任意用户SQL。 */
  function quote(value) { return "'" + value.replaceAll("'", "''") + "'"; }
  /** api 通过公开协议管理账号，凭据仅存内存，错误只报告路径和状态。 */
  async function api(method, path, status, body, auth = token) {
    const response = await fetch(base + path, { method, headers: { Connection: 'close', 'Content-Type': 'application/json', ...(auth ? { Authorization: 'Bearer ' + auth } : {}) }, body: body === undefined ? undefined : JSON.stringify(body), signal: AbortSignal.timeout(30000) });
    assert.equal(response.status, status, path);
    return status === 204 ? undefined : response.json();
  }
  /** ready 轮询公开ping，不重放创建操作；进程启动期间允许连接拒绝。 */
  async function ready() {
    const end = Date.now() + 60000;
    while (Date.now() < end) { try { address(); if ((await fetch(base + '/api/server/ping', { headers: { Connection: 'close' }, signal: AbortSignal.timeout(1000) })).ok) return; } catch {} await new Promise(resolve => setTimeout(resolve, 100)); }
    throw Error('Owned API readiness timeout');
  }
  /** archive 在下一次启动前保存当前代完整日志，仅对当前内存凭据做精确脱敏。 */
  function archive() {
    const result = spawnSync('docker', ['logs', identity.project + '-api-1'], { encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 });
    assert.equal(result.status, 0);
    let text = result.stdout + '\n' + result.stderr;
    for (const secret of secrets) if (secret) text = text.replaceAll(secret, '<redacted>');
    fs.writeFileSync(output + '/api-' + generation++ + '.sanitized.log', text, { mode: 0o600 });
  }
  /** control 在未改动worker中建立、检查或回收当前固定根；不运行另一个API。 */
  function control(action) {
    const program = String.raw`const fs=require('fs'),crypto=require('crypto');let input='';process.stdin.on('data',chunk=>input+=chunk).on('end',()=>{
      const v=JSON.parse(input);if(!/^lifecycle1970-\d+-[a-f0-9]+$/.test(v.runID))throw Error('Invalid fixture root');
      const root='/data/'+v.runID,file=root+'/original1970.bmp',upload='/data/upload/'+v.userID;
      /** files 返回当前用户上传树的普通文件，不跟随链接，供观察真实在途写入及取消后清理。 */
      function files(directory){if(!fs.existsSync(directory))return[];return fs.readdirSync(directory).flatMap(name=>{const path=directory+'/'+name,stat=fs.lstatSync(path);return stat.isDirectory()?files(path):[{path:path.slice(upload.length),bytes:stat.size}];});}
      let result;
      if(v.action==='create'){fs.mkdirSync(root);const width=4096,height=4096,size=54+width*height*3,header=Buffer.alloc(54);header.write('BM');header.writeUInt32LE(size,2);header.writeUInt32LE(54,10);header.writeUInt32LE(40,14);header.writeInt32LE(width,18);header.writeInt32LE(height,22);header.writeUInt16LE(1,26);header.writeUInt16LE(24,28);header.writeUInt32LE(size-54,34);const fd=fs.openSync(file,'wx',0o600),hash=crypto.createHash('sha256'),checksum=crypto.createHash('sha1');fs.writeSync(fd,header);hash.update(header);checksum.update(header);const chunk=Buffer.alloc(49152,0x39);for(let left=size-54;left>0;){const next=chunk.subarray(0,Math.min(left,chunk.length));fs.writeSync(fd,next);hash.update(next);checksum.update(next);left-=next.length;}fs.closeSync(fd);fs.utimesSync(file,86400,86400);result={size,sha256:hash.digest('hex'),checksum:checksum.digest('hex'),path:file};}
      else if(v.action==='proof')result={size:fs.statSync(file).size,sha256:crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex'),uploads:files(upload)};
      else if(v.action==='uploads')result=files(upload);
      else if(v.action==='cleanup'){fs.rmSync(root,{recursive:true,force:true});result=!fs.existsSync(root);}
      else throw Error('Invalid fixture action');console.log(JSON.stringify(result));});`;
    return JSON.parse(execFileSync('docker', ['exec', '-i', identity.project + '-worker-1', 'node', '-e', program], { input: JSON.stringify({ action, runID, userID: user?.id }), encoding: 'utf8' }));
  }
  /** download 在首个非空数据块暂停读取，返回实际started/done；done记录完整性和SHA，不将连接中断冒充完成。 */
  function download() {
    let response, received = 0, complete = false, finished = false, begin, finish;
    const hash = createHash('sha256');
    const started = new Promise(resolve => { begin = resolve; }), done = new Promise(resolve => { finish = resolve; });
    /** settle 只发布一次实际终态，保留HTTP声明长度、接收量及是否收到完整end。 */
    const settle = error => { if (finished) return; finished = true; finish({ status: response?.statusCode, declaredBytes: Number(response?.headers['content-length']), received, complete, sha256: hash.digest('hex'), error: error?.code ?? error?.message ?? null }); };
    const request = http.get(base + '/api/assets/' + assetID + '/original', { headers: { Authorization: 'Bearer ' + token, Connection: 'close' } }, value => {
      response = value;
      value.on('data', bytes => { received += bytes.length; hash.update(bytes); if (received === bytes.length) { value.pause(); begin({ received, declaredBytes: Number(value.headers['content-length']) }); } });
      value.on('end', () => { complete = true; settle(); });
      value.on('error', settle);
      value.on('aborted', () => settle({ code: 'ABORTED' }));
    });
    request.setTimeout(20000, () => request.destroy(Error('Download timeout')));
    request.on('error', error => { begin({ error: error.message }); settle(error); });
    return { started, done, resume: () => response?.resume(), abort: () => { response?.destroy(); request.destroy(); } };
  }
  try {
    await ready(); assert.equal(sql('SELECT count(*)FROM asset;'), '0');
    const credentials = JSON.parse(fs.readFileSync(state + '/admin.json')); secrets.push(credentials.password);
    admin = (await api('POST', '/api/auth/login', 201, credentials, null)).accessToken; secrets.push(admin);
    const login = { email: runID + '@example.invalid', name: 'Lifecycle 1970', password: randomBytes(24).toString('hex'), shouldChangePassword: false }; secrets.push(login.password);
    user = await api('POST', '/api/admin/users', 201, login, admin);
    token = (await api('POST', '/api/auth/login', 201, login, null)).accessToken; secrets.push(token);
    fs.writeFileSync(output + '/owned-fixtures.json', JSON.stringify({ runID, assetID, userID: user.id }));
    fixture = control('create');
    sql(`INSERT INTO asset(id,"ownerId",type,"originalPath","originalFileName","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm",visibility)VALUES(${quote(assetID)},${quote(user.id)},'IMAGE',${quote(fixture.path)},'original1970.bmp','1970-01-02','1970-01-02','1970-01-02',decode('${fixture.checksum}','hex'),'sha1','timeline');INSERT INTO asset_exif("assetId","fileSizeInByte")VALUES(${quote(assetID)},${fixture.size});`);
    // 先证明客户端确实在接收未完成的原片，再中断读取；服务器仍须可用且原文件不变。
    const cancelled = download(); const cancelledStart = await cancelled.started;
    assert(cancelledStart.received > 0 && cancelledStart.received < fixture.size);
    cancelled.abort(); observations.clientCancelledDownload = { started: cancelledStart, terminal: await cancelled.done };
    await api('GET', '/api/server/ping', 200, undefined, null);
    // Multipart保持未结束，先从磁盘确认真实暂存字节，再主动断开，不用socket.write成功替代服务端接收证据。
    const boundary = runID, prefix = Buffer.from('--' + boundary + '\r\nContent-Disposition: form-data; name="fileCreatedAt"\r\n\r\n1970-01-02T00:00:00Z\r\n--' + boundary + '\r\nContent-Disposition: form-data; name="fileModifiedAt"\r\n\r\n1970-01-02T00:00:00Z\r\n--' + boundary + '\r\nContent-Disposition: form-data; name="assetData"; filename="cancelled1970.bmp"\r\nContent-Type: image/bmp\r\n\r\n');
    const upload = http.request(base + '/api/assets', { method: 'POST', headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'multipart/form-data; boundary=' + boundary, 'Content-Length': prefix.length + fixture.size + boundary.length + 8, Connection: 'close' } });
    upload.on('error', () => {}); upload.on('response', response => response.resume()); upload.write(prefix); upload.write(Buffer.alloc(65536, 0x39));
    const uploadEnd = Date.now() + 10000; let pending;
    do { pending = control('uploads'); if (pending.some(file => file.bytes > 0)) break; assert(Date.now() < uploadEnd, 'No actual in-flight upload'); await new Promise(resolve => setTimeout(resolve, 100)); } while (true);
    upload.destroy();
    const cleanupEnd = Date.now() + 15000; let after;
    do { after = control('uploads'); if (after.length === 0) break; assert(Date.now() < cleanupEnd, 'Cancelled upload retained a file'); await new Promise(resolve => setTimeout(resolve, 100)); } while (true);
    assert.equal(sql(`SELECT count(*)FROM asset WHERE"ownerId"=${quote(user.id)};`), '1');
    observations.clientCancelledUpload = { observedStagedBytes: pending.reduce((sum, file) => sum + file.bytes, 0), remainingFiles: after.length, createdAssets: 0 };
    const transfer = download(); const inFlight = await transfer.started;
    assert(inFlight.received > 0 && inFlight.received < fixture.size);
    const before = inspect('api'); assert(before.State.Running && before.State.Pid > 0);
    archive(); const signalledAt = Date.now(); execFileSync('docker', ['kill', '--signal', 'TERM', before.Id], { stdio: 'pipe' });
    // 保持原下载暂停，用全新连接验证监听已停止，不能把已存在连接的响应当成仍接受新请求。
    const probeEnd = Date.now() + 5000; let rejected = false;
    while (Date.now() < probeEnd) { try { await fetch(base + '/api/server/ping', { headers: { Connection: 'close' }, signal: AbortSignal.timeout(500) }); } catch { rejected = true; break; } await new Promise(resolve => setTimeout(resolve, 50)); }
    assert(rejected, 'SIGTERM still accepts new connections');
    const held = inspect('api').State.Running;
    transfer.resume(); const terminal = await transfer.done;
    const exitEnd = Date.now() + 20000; let stopped;
    do { stopped = inspect('api'); if (!stopped.State.Running) break; assert(Date.now() < exitEnd, 'SIGTERM exit timeout'); await new Promise(resolve => setTimeout(resolve, 100)); } while (true);
    assert.equal(stopped.State.OOMKilled, false);
    const native = before.Config.Entrypoint?.[0] === '/immich-api';
    if (native) { assert.equal(held, true, 'Go exited before its live response drained'); assert.equal(terminal.complete, true); assert.equal(terminal.received, fixture.size); assert.equal(terminal.sha256, fixture.sha256); assert.equal(stopped.State.ExitCode, 0); }
    observations.sigtermDownload = { signal: 'SIGTERM', containerID: before.Id, pidBefore: before.State.Pid, bytesAtSignal: inFlight.received, newConnectionsRejected: rejected, runningWhilePaused: held, terminal, exitCode: stopped.State.ExitCode, oomKilled: false, elapsedMs: Date.now() - signalledAt };
    archive(); execFileSync('docker', ['start', before.Id], { stdio: 'pipe' }); await ready();
    const restarted = inspect('api'); assert.equal(restarted.Id, before.Id); assert.notEqual(restarted.State.StartedAt, before.State.StartedAt);
    assert.equal(inspect('worker').Id, worker.Id); assert.equal(inspect('worker').State.StartedAt, worker.State.StartedAt);
    const retained = control('proof'); assert.equal(retained.sha256, fixture.sha256); assert.equal(retained.size, fixture.size); assert.deepEqual(retained.uploads, []);
    const recovered = download(); await recovered.started; recovered.resume(); const recoveredTerminal = await recovered.done;
    assert(recoveredTerminal.complete); assert.equal(recoveredTerminal.sha256, fixture.sha256);
    observations.restart = { sameContainerNewProcess: true, previousStartedAt: before.State.StartedAt, startedAt: restarted.State.StartedAt, workerUnchanged: true, retainedOriginal: true, downloadedBytes: recoveredTerminal.received, sha256: recoveredTerminal.sha256 };
    // 使用合法小BMP保持上传读取中；磁盘已有字节后发送SIGTERM，再完成剩余正文，不用空闲退出冒充上传排空。
    const image = Buffer.alloc(54 + 64 * 48 * 3, 0x52); image.fill(0, 0, 54); image.write('BM'); image.writeUInt32LE(image.length, 2); image.writeUInt32LE(54, 10); image.writeUInt32LE(40, 14); image.writeInt32LE(64, 18); image.writeInt32LE(48, 22); image.writeUInt16LE(1, 26); image.writeUInt16LE(24, 28); image.writeUInt32LE(image.length - 54, 34);
    const suffix = Buffer.from('\r\n--' + boundary + '--\r\n');
    let finishUpload; const uploadDone = new Promise(resolve => { finishUpload = resolve; });
    const drainingUpload = http.request(base + '/api/assets', { method: 'POST', headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'multipart/form-data; boundary=' + boundary, 'Content-Length': prefix.length + image.length + suffix.length, Connection: 'close' } }, response => {
      const chunks = []; response.on('data', value => chunks.push(value)); response.on('end', () => { let value; try { value = JSON.parse(Buffer.concat(chunks)); } catch {} finishUpload({ status: response.statusCode, value }); }); response.on('error', error => finishUpload({ error: error.code }));
    });
    drainingUpload.setTimeout(20000, () => drainingUpload.destroy(Error('Upload drain timeout')));
    drainingUpload.on('error', error => finishUpload({ error: error.code ?? error.message }));
    drainingUpload.write(prefix); drainingUpload.write(image.subarray(0, 4096));
    const pendingEnd = Date.now() + 10000; let staged;
    do { staged = control('uploads'); if (staged.some(file => file.bytes > 0)) break; assert(Date.now() < pendingEnd, 'Upload was not actually in flight'); await new Promise(resolve => setTimeout(resolve, 100)); } while (true);
    const uploadBefore = inspect('api'); archive(); execFileSync('docker', ['kill', '--signal', 'TERM', uploadBefore.Id], { stdio: 'pipe' });
    const rejectEnd = Date.now() + 5000; let uploadRejected = false;
    while (Date.now() < rejectEnd) { try { await fetch(base + '/api/server/ping', { headers: { Connection: 'close' }, signal: AbortSignal.timeout(500) }); } catch { uploadRejected = true; break; } await new Promise(resolve => setTimeout(resolve, 50)); }
    assert(uploadRejected, 'Upload shutdown still accepts new connections');
    const uploadHeld = inspect('api').State.Running;
    if (!drainingUpload.destroyed) drainingUpload.end(Buffer.concat([image.subarray(4096), suffix]));
    const uploadTerminal = await uploadDone;
    const uploadExitEnd = Date.now() + 20000; let uploadStopped;
    do { uploadStopped = inspect('api'); if (!uploadStopped.State.Running) break; assert(Date.now() < uploadExitEnd, 'Upload shutdown exit timeout'); await new Promise(resolve => setTimeout(resolve, 100)); } while (true);
    assert.equal(uploadStopped.State.OOMKilled, false);
    if (native) { assert(uploadHeld); assert.equal(uploadTerminal.status, 201); assert.equal(uploadTerminal.value.status, 'created'); assert.equal(uploadStopped.State.ExitCode, 0); }
    archive(); execFileSync('docker', ['start', uploadBefore.Id], { stdio: 'pipe' }); await ready();
    let downloadedUpload;
    if (uploadTerminal.status === 201) {
      const id = uploadTerminal.value.id; assert.match(id, /^[a-f0-9-]{36}$/);
      assert.equal(sql(`SELECT count(*)FROM asset WHERE id=${quote(id)}AND"ownerId"=${quote(user.id)}AND checksum=decode('${createHash('sha1').update(image).digest('hex')}','hex');`), '1');
      const response = await fetch(base + '/api/assets/' + id + '/original', { headers: { Authorization: 'Bearer ' + token }, signal: AbortSignal.timeout(10000) }); assert.equal(response.status, 200);
      const bytes = Buffer.from(await response.arrayBuffer()); assert.deepEqual(bytes, image); downloadedUpload = { bytes: bytes.length, sha256: createHash('sha256').update(bytes).digest('hex') };
      // 排空成功还须由未重启的原worker完成实际元数据任务，不能只验证201或文件存在。
      const metadataEnd = Date.now() + 60000; let metadata;
      do {
        metadata = JSON.parse(sql(`SELECT COALESCE(json_agg(json_build_object('status',t.status,'width',a.width,'height',a.height)),'[]'::json)FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction'WHERE a.id=${quote(id)}AND a."ownerId"=${quote(user.id)};`))[0];
        assert(metadata?.status !== 'failed', 'Retained worker failed drained upload');
        if (metadata?.status === 'completed') break;
        assert(Date.now() < metadataEnd, 'Retained worker did not complete drained upload');
        await new Promise(resolve => setTimeout(resolve, 100));
      } while (true);
      assert.equal(metadata.width, 64); assert.equal(metadata.height, 48); downloadedUpload.workerMetadata = metadata;
    }
    assert.equal(control('proof').sha256, fixture.sha256);
    assert.equal(inspect('worker').Id, worker.Id); assert.equal(inspect('worker').State.StartedAt, worker.State.StartedAt);
    observations.sigtermUpload = { actualStagedBytes: staged.reduce((sum, file) => sum + file.bytes, 0), newConnectionsRejected: true, runningWhileBodyHeld: uploadHeld, responseStatus: uploadTerminal.status ?? null, error: uploadTerminal.error ?? null, exitCode: uploadStopped.State.ExitCode, downloadedAfterRestart: downloadedUpload ?? null, originalUnchanged: true, workerUnchanged: true };
    // 不再补齐另一次实际上传，保持客户端连接直到服务端自行退出；验证真实关闭期限及新暂存文件的回收。
    const beforeStall = control('uploads'), priorPaths = new Set(beforeStall.map(file => file.path));
    const assetsBeforeStall = sql(`SELECT count(*)FROM asset WHERE"ownerId"=${quote(user.id)};`);
    let finishStall; const stallDone = new Promise(resolve => { finishStall = resolve; });
    const stalledUpload = http.request(base + '/api/assets', { method: 'POST', headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'multipart/form-data; boundary=' + boundary, 'Content-Length': prefix.length + image.length + suffix.length, Connection: 'close' } }, response => {
      response.resume(); response.on('end', () => finishStall({ status: response.statusCode })); response.on('error', error => finishStall({ error: error.code }));
    });
    stalledUpload.on('error', error => finishStall({ error: error.code ?? error.message }));
    stalledUpload.write(prefix); stalledUpload.write(image.subarray(0, 4096));
    const stagingEnd = Date.now() + 10000; let pendingStall;
    do { pendingStall = control('uploads').filter(file => !priorPaths.has(file.path)); if (pendingStall.some(file => file.bytes > 0)) break; assert(Date.now() < stagingEnd, 'Stalled upload did not write actual bytes'); await new Promise(resolve => setTimeout(resolve, 100)); } while (true);
    const stallBefore = inspect('api'); archive(); const stallSignalledAt = Date.now(); execFileSync('docker', ['kill', '--signal', 'TERM', stallBefore.Id], { stdio: 'pipe' });
    const stallExitEnd = Date.now() + 25000; let stallStopped;
    do { stallStopped = inspect('api'); if (!stallStopped.State.Running) break; assert(Date.now() < stallExitEnd, 'Stalled upload shutdown was not bounded'); await new Promise(resolve => setTimeout(resolve, 100)); } while (true);
    const elapsedMs = Date.now() - stallSignalledAt;
    assert.equal(stallStopped.State.OOMKilled, false);
    const stallTerminal = await Promise.race([stallDone, new Promise(resolve => setTimeout(() => resolve({ clientTerminalPending: true }), 1000))]);
    stalledUpload.destroy();
    const afterStall = control('uploads'), newStallFiles = afterStall.filter(file => !priorPaths.has(file.path));
    assert.equal(sql(`SELECT count(*)FROM asset WHERE"ownerId"=${quote(user.id)};`), assetsBeforeStall);
    assert.equal(control('proof').sha256, fixture.sha256);
    observations.sigtermStalledUpload = { actualStagedBytes: pendingStall.reduce((sum, file) => sum + file.bytes, 0), clientDidNotCompleteBody: true, elapsedMs, exitCode: stallStopped.State.ExitCode, oomKilled: false, terminal: stallTerminal, remainingNewFiles: newStallFiles.length, retainedPreviousFiles: beforeStall.every(file => afterStall.some(value => value.path === file.path && value.bytes === file.bytes)), newAssets: 0, originalUnchanged: true };
    if (native) { assert(elapsedMs >= 14000 && elapsedMs <= 23000, 'Expected actual fifteen-second shutdown deadline'); assert.deepEqual(newStallFiles, [], 'Stalled shutdown retained a new upload file'); }
    archive(); execFileSync('docker', ['start', stallBefore.Id], { stdio: 'pipe' }); await ready();
    assert.equal(inspect('worker').Id, worker.Id); assert.equal(inspect('worker').State.StartedAt, worker.State.StartedAt);
    if (uploadTerminal.status === 201) {
      const response = await fetch(base + '/api/assets/' + uploadTerminal.value.id + '/original', { headers: { Authorization: 'Bearer ' + token }, signal: AbortSignal.timeout(10000) });
      assert.equal(response.status, 200); assert.deepEqual(Buffer.from(await response.arrayBuffer()), image);
      observations.sigtermStalledUpload.retainedCompletedUploadBytesVerified = true;
    }
  } catch (error) { failure = error.message; }
  finally {
    try {
      if (!inspect('api').State.Running) { archive(); execFileSync('docker', ['start', identity.project + '-api-1'], { stdio: 'pipe' }); }
      await ready();
      if (user) {
        sql(`DELETE FROM asset WHERE id=${quote(assetID)}AND"ownerId"=${quote(user.id)}AND"originalPath"=${quote('/data/' + runID + '/original1970.bmp')};`);
        if (fixture) assert(control('cleanup'));
        await api('DELETE', '/api/admin/users/' + user.id, 200, { force: true }, admin);
        const end = Date.now() + 30000;
        while (sql(`SELECT count(*)FROM "user"WHERE id=${quote(user.id)};`) !== '0') { assert(Date.now() < end, 'Owned user cleanup timeout'); await new Promise(resolve => setTimeout(resolve, 100)); }
        assert.deepEqual(control('uploads'), [], 'Owned user upload files remained after deletion');
      }
      if (admin) await api('POST', '/api/auth/logout', 200, undefined, admin);
      assert.equal(sql('SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM "user"WHERE"isAdmin"=false);'), '0|0');
      assert.equal(inspect('worker').Id, worker.Id); archive(); cleanup = { ownedRowsAndFilesRemoved: true, apiRunning: true, workerUnchanged: true };
    } catch (error) { failure ??= error.message; cleanup = { retainedForReconciliation: true }; }
  }
  const result = { runID, apiImage: identity.api, passed: !failure, failure, observations, cleanup, evidence: output, scope: 'Actual cancellation, SIGTERM drain and stalled-upload deadline with owned files; source abort and Go drain recorded separately. Unavailable-dependency startup and all connection/resource boundaries remain unverified' };
  fs.writeFileSync(output + '/summary.json', JSON.stringify(result, null, 2)); results.push(result);
  if (failure) break;
}
console.log(JSON.stringify({ runID, results }, null, 2));
if (results.length !== states.length || results.some(result => !result.passed)) process.exitCode = 1;
