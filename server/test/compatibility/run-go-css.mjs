/** 对照公开CSS实体、阈值、压缩及缓存；仅临时修改已归属隔离栈的theme配置，finally恢复API配置和原持久行。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import http from 'node:http';
import zlib from 'node:zlib';
import { createHash, randomBytes } from 'node:crypto';
import { execFileSync } from 'node:child_process';

const states = process.argv.slice(2);
assert.equal(states.length, 2); assert(states.every(value => value.startsWith('/')));
const runID = 'css1970-' + Date.now() + '-' + randomBytes(3).toString('hex'), results = [];
const profiles = [['empty', ''], ['small', '/*1970*/:root{--synthetic:1}'], ...[1023, 1024, 1025].map(size => ['bytes-' + size, '/*' + 'x'.repeat(size - 4) + '*/']), ['unicode', '/*1970 汉字😀 <tag> & "quote" \u2028 \u2029*/\n'.repeat(300)], ['large', '/*1970*/:root{--synthetic:1}\n'.repeat(3000)]];
const selected = ['content-type', 'content-length', 'content-encoding', 'etag', 'vary', 'cache-control', 'last-modified', 'accept-ranges', 'content-range'];
/** digest 返回完整字节摘要，日志不保存配置或认证正文。 */
function digest(bytes) { return createHash('sha256').update(bytes).digest('hex'); }
/** etag 计算原res.send基于未压缩UTF-8实体的强校验值，用于逐端独立核验。 */
function etag(bytes) { return '"' + bytes.length.toString(16) + '-' + createHash('sha1').update(bytes).digest('base64').replace(/=+$/, '') + '"'; }
for (const state of states) {
  const identity = JSON.parse(fs.readFileSync(state + '/identity.json'));
  assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(state).digest('hex').slice(0, 10));
  const peers = {};
  for (const [role, image] of [['api', identity.api], ['worker', identity.worker], ['database', identity.postgres], ['redis', identity.redis]]) {
    const value = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-' + role + '-1']))[0];
    assert.equal(value.Image, image); assert.equal(value.Config.Labels['com.docker.compose.project'], identity.project);
    assert(value.Mounts.every(mount => mount.Type === 'volume' && mount.Name.startsWith(identity.project + '_'))); peers[role] = value;
  }
  assert(JSON.parse(execFileSync('docker', ['network', 'inspect', identity.project + '_default']))[0].Internal);
  const ip = peers.api.NetworkSettings.Networks[identity.project + '_default'].IPAddress, base = 'http://' + ip + ':2283';
  const output = state + '/runs/' + runID; fs.mkdirSync(output, { recursive: true, mode: 0o700 });
  let admin, original, snapshot, changed = false, failure, cleanup; const records = [], wire = [];
  /** captureFailure 将可能含配置差异的诊断只写受限文件；公开摘要仅含错误类型及合成用例标签。 */
  function captureFailure(error) { fs.appendFileSync(output + '/failure-detail.private.log', String(error.stack ?? error) + '\n', { mode: 0o600 }); return error.name + ' at ' + (records.at(-1)?.profile ?? 'setup') + '/' + (records.at(-1)?.label ?? 'configuration'); }
  /** sql 仅访问已核验的隔离库；只恢复本轮保存的system-config行，不改任何图库/迁移。 */
  function sql(query) { return execFileSync('docker', ['exec', '-i', identity.project + '-database-1', 'psql', '-XAtq', '-U', 'postgres', '-d', 'immich', '-v', 'ON_ERROR_STOP=1'], { input: query, encoding: 'utf8' }).trim(); }
  /** persisted 返回配置行的存在性及JSON值，不能把此私有快照输出到日志或终端。 */
  function persisted() { return JSON.parse(sql("SELECT jsonb_build_object('present',EXISTS(SELECT 1 FROM system_metadata WHERE key='system-config'),'value',(SELECT value FROM system_metadata WHERE key='system-config'));")); }
  /** api 仅做隔离管理员登录、配置更新和注销；认证及完整配置响应只存内存/受限快照。 */
  async function api(method, path, status, body, auth = admin) {
    const response = await fetch(base + path, { method, headers: { 'Content-Type': 'application/json', ...(auth ? { Authorization: 'Bearer ' + auth } : {}) }, body: body === undefined ? undefined : JSON.stringify(body), signal: AbortSignal.timeout(30000) });
    assert.equal(response.status, status, path); return response.json();
  }
  /** css 以独立HTTP读取原始压缩字节；实际解码并核对实体，比较协议头及解码摘要，另存压缩线摘要。 */
  async function css(profile, method, body, label, headers = {}, expected = 200, encoding = null) {
    const response = await new Promise((resolve, reject) => {
      const request = http.request({ hostname: ip, port: 2283, path: '/custom.css', method, headers: { Connection: 'close', ...headers } }, response => {
        const chunks = []; response.on('data', chunk => chunks.push(chunk)); response.on('error', reject);
        response.on('end', () => resolve({ status: response.statusCode, headers: response.headers, bytes: Buffer.concat(chunks) }));
      });
      request.setTimeout(15000, () => request.destroy(Error('CSS HTTP timeout'))); request.on('error', reject); request.end();
    });
    const actualEncoding = response.headers['content-encoding'] ?? null;
    let decoded = response.bytes;
    if (response.bytes.length && actualEncoding === 'gzip') decoded = zlib.gunzipSync(response.bytes);
    if (response.bytes.length && actualEncoding === 'deflate') decoded = zlib.inflateSync(response.bytes);
    if (response.bytes.length && actualEncoding === 'br') decoded = zlib.brotliDecompressSync(response.bytes);
    const record = { profile, label, method, status: response.status, headers: Object.fromEntries(selected.map(name => [name, response.headers[name] ?? null])), decodedBytes: decoded.length, decodedSHA256: digest(decoded) };
    records.push(record); wire.push({ profile, label, method, bytes: response.bytes.length, sha256: digest(response.bytes) });
    fs.writeFileSync(output + '/http.json', JSON.stringify(records, null, 2)); fs.writeFileSync(output + '/wire.json', JSON.stringify(wire, null, 2));
    assert.equal(response.status, expected, profile + ' ' + label); assert.equal(actualEncoding, encoding, profile + ' ' + label);
    assert.equal(response.headers.etag, etag(body), profile + ' ' + label + ' ETag');
    if (expected === 304) { assert.equal(response.headers['content-type'], undefined); assert.equal(response.headers['content-length'], undefined); assert.equal(decoded.length, 0); }
    else {
      assert.equal(response.headers['content-type'], 'text/css; charset=utf-8');
      if (encoding) assert.equal(response.headers['content-length'], undefined); else assert.equal(Number(response.headers['content-length']), body.length);
      assert(decoded.equals(method === 'HEAD' ? Buffer.alloc(0) : body), profile + ' ' + label + ' entity');
    }
  }
  try {
    assert.equal(sql('SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM "user"WHERE"isAdmin"=false);'), '0|0');
    snapshot = persisted(); fs.writeFileSync(output + '/original-persisted-config.json', JSON.stringify(snapshot), { mode: 0o600 });
    const credentials = JSON.parse(fs.readFileSync(state + '/admin.json')); admin = (await api('POST', '/api/auth/login', 201, credentials, null)).accessToken;
    original = await api('GET', '/api/system-config', 200); fs.writeFileSync(output + '/original-api-config.json', JSON.stringify(original), { mode: 0o600 });
    for (const [profile, text] of profiles) {
      changed = true; await api('PUT', '/api/system-config', 200, { ...original, theme: { ...original.theme, customCss: text } });
      const body = Buffer.from(text), strong = etag(body);
      for (const [label, value, selectedEncoding] of [['absent', undefined, null], ['identity', 'identity', null], ['gzip', 'gzip', 'gzip'], ['deflate', 'deflate', 'deflate'], ['br', 'br', 'br'], ['preferred-br', 'gzip, br', 'br'], ['all-forbidden', 'gzip;q=0,br;q=0,deflate;q=0,identity;q=0', null], ['unknown', 'zstd', null]]) {
        await css(profile, 'GET', body, label, value === undefined ? {} : { 'Accept-Encoding': value }, 200, body.length >= 1024 ? selectedEncoding : null);
      }
      await css(profile, 'HEAD', body, 'head-gzip', { 'Accept-Encoding': 'gzip' });
      await css(profile, 'GET', body, 'fresh', { 'If-None-Match': strong }, 304);
      await css(profile, 'HEAD', body, 'head-fresh', { 'If-None-Match': strong, 'Accept-Encoding': 'gzip' }, 304);
      await css(profile, 'GET', body, 'weak-fresh', { 'If-None-Match': 'W/' + strong }, 304);
      await css(profile, 'GET', body, 'star-fresh', { 'If-None-Match': '*' }, 304);
      await css(profile, 'GET', body, 'not-fresh', { 'If-None-Match': '"synthetic-mismatch"' });
      await css(profile, 'GET', body, 'request-no-cache', { 'If-None-Match': strong, 'Cache-Control': 'no-cache' });
      await css(profile, 'GET', body, 'etag-priority-over-date', { 'If-None-Match': strong, 'If-Modified-Since': 'Fri, 01 Jan 2100 00:00:00 GMT' }, 304);
      await css(profile, 'GET', body, 'date-without-etag', { 'If-Modified-Since': 'Fri, 01 Jan 2100 00:00:00 GMT' });
      await css(profile, 'GET', body, 'etag-priority-over-invalid-date', { 'If-None-Match': strong, 'If-Modified-Since': 'synthetic-invalid' }, 304);
      await css(profile, 'GET', body, 'uppercase-cache-directive', { 'If-None-Match': strong, 'Cache-Control': 'NO-CACHE' }, 304);
      await css(profile, 'GET', body, 'cache-directive-substring', { 'If-None-Match': strong, 'Cache-Control': 'synthetic-no-cache' }, 304);
      await css(profile, 'GET', body, 'cache-directive-parameter', { 'If-None-Match': strong, 'Cache-Control': 'no-cache=synthetic' }, 304);
      await css(profile, 'GET', body, 'no-cache-list', { 'If-None-Match': strong, 'Cache-Control': 'public, no-cache, max-age=30' });
      await css(profile, 'GET', body, 'etag-list', { 'If-None-Match': '"synthetic-mismatch", W/' + strong }, 304);
      await css(profile, 'GET', body, 'range-not-file', { Range: 'bytes=0-8' });
    }
  } catch (error) { failure = captureFailure(error); }
  finally {
    try {
      if (changed) await api('PUT', '/api/system-config', 200, original);
      if (snapshot) {
        if (snapshot.present) sql("INSERT INTO system_metadata(key,value)VALUES('system-config',convert_from(decode('" + Buffer.from(JSON.stringify(snapshot.value)).toString('hex') + "','hex'),'UTF8')::jsonb)ON CONFLICT(key)DO UPDATE SET value=excluded.value;");
        else sql("DELETE FROM system_metadata WHERE key='system-config';");
        assert.deepEqual(persisted(), snapshot);
      }
      if (original) assert.deepEqual(await api('GET', '/api/system-config', 200), original);
      if (admin) await api('POST', '/api/auth/logout', 200);
      for (const [role, previous] of Object.entries(peers)) { const value = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-' + role + '-1']))[0]; assert.equal(value.Id, previous.Id); assert.equal(value.State.StartedAt, previous.State.StartedAt); }
      assert.equal(sql('SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM "user"WHERE"isAdmin"=false);'), '0|0');
      cleanup = { originalAPIAndPersistedConfigurationRestored: true, noUserOrMediaCreated: true, allContainersUnchanged: true };
    } catch (error) { failure ??= captureFailure(error); cleanup = { retainedForReconciliation: true }; }
  }
  const summary = { runID, apiImage: identity.api, passed: !failure, failure, requests: records.length, profiles: profiles.length, cleanup, evidence: output };
  fs.writeFileSync(output + '/summary.json', JSON.stringify(summary, null, 2)); results.push({ summary, records, wire }); if (failure) break;
}
const differences = [], compressionWireVariations = [];
if (results.length === 2) for (let index = 0; index < results[0].records.length; index++) {
  if (JSON.stringify(results[0].records[index]) !== JSON.stringify(results[1].records[index])) differences.push({ source: results[0].records[index], candidate: results[1].records[index] });
  if (JSON.stringify(results[0].wire[index]) !== JSON.stringify(results[1].wire[index])) compressionWireVariations.push({ source: results[0].wire[index], candidate: results[1].wire[index] });
}
const responseParity = results.length === 2 && results.every(value => value.summary.passed) && differences.length === 0;
console.log(JSON.stringify({ runID, results: results.map(value => value.summary), responseParity, differences, compressionWireVariations, comparisonRule: 'Compare all selected headers and decoded entity bytes/digests; verify strong ETag against original entity; retain compressed wire differences separately' }, null, 2));
if (!responseParity) process.exitCode = 1;
