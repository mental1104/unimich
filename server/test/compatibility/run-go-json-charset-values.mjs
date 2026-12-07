/** 字符集真实DTO/持久化闭环：只创建本轮空相簿，核对POST/GET及独立数据库存值，finally删除并注销。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { createHash, randomBytes } from 'node:crypto';
import { execFileSync } from 'node:child_process';
const states = process.argv.slice(2); assert.equal(states.length, 2); assert(states.every(value => value.startsWith('/')));
const runID = 'charsetvalues1970-' + Date.now() + '-' + randomBytes(3).toString('hex');
const profiles = [['utf-8', 'utf-8'], ['utf-16', 'utf-16be'], ['utf-16-le', 'utf-16le'], ['utf-32', 'utf-32be'], ['utf-32-le', 'utf-32le'], ['utf-7', 'utf-7'], ['utf-7-imap', 'utf-7-imap']];
const bodies = profiles.map(([charset]) => ({ charset, body: { albumName: runID + ' 汉😀+& /% ' + charset, description: 'Synthetic 1970 汉😀 + & / % " \\ text', assetIds: [] } }));
const sourceIdentity = JSON.parse(fs.readFileSync(states[0] + '/identity.json'));
assert.equal(sourceIdentity.project, 'immich-contract-' + createHash('sha256').update(states[0]).digest('hex').slice(0, 10));
const sourceContainer = JSON.parse(execFileSync('docker', ['inspect', sourceIdentity.project + '-api-1']))[0]; assert.equal(sourceContainer.Image, sourceIdentity.api); assert.equal(sourceContainer.Config.Labels['com.docker.compose.project'], sourceIdentity.project);
// 仅在冻结原版的独立只读进程编码公开请求；Go端既不调用该进程，也不依赖Node来服务请求。
const encoder = 'const{createRequire}=require("node:module");const req=createRequire(require.resolve("body-parser")),iconv=req("iconv-lite");let text="";process.stdin.on("data",x=>text+=x).on("end",()=>{const values=JSON.parse(text);console.log(JSON.stringify(values.map(v=>iconv.encode(JSON.stringify(v.body),v.encoding,{addBOM:false}).toString("base64"))));});';
const encoded = JSON.parse(execFileSync('docker', ['exec', '-i', '-w', '/usr/src/app/server', sourceIdentity.project + '-api-1', 'node', '-e', encoder], { input: JSON.stringify(bodies.map((value, index) => ({ body: value.body, encoding: profiles[index][1] }))), encoding: 'utf8' }));
const results = [];
for (const state of states) {
  const identity = JSON.parse(fs.readFileSync(state + '/identity.json'));
  assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(state).digest('hex').slice(0, 10));
  for (const [role, image] of [['api', identity.api], ['worker', identity.worker], ['database', identity.postgres]]) { const c = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-' + role + '-1']))[0]; assert.equal(c.Image, image); assert.equal(c.Config.Labels['com.docker.compose.project'], identity.project); assert(c.Mounts.every(value => value.Type === 'volume' && value.Name.startsWith(identity.project + '_'))); }
  assert(JSON.parse(execFileSync('docker', ['network', 'inspect', identity.project + '_default']))[0].Internal);
  const c = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-api-1']))[0], base = 'http://' + c.NetworkSettings.Networks[identity.project + '_default'].IPAddress + ':2283';
  const output = state + '/runs/' + runID; fs.mkdirSync(output, { recursive: true, mode: 0o700 });
  const ids = [], records = []; let admin, failure, cleanup;
  /** sql 只读已归属数据库，检查相簿真实内容及终态；UUID受格式约束，不拼入认证凭据。 */
  function sql(query) { return execFileSync('docker', ['exec', '-i', identity.project + '-database-1', 'psql', '-XAtq', '-U', 'postgres', '-d', 'immich', '-v', 'ON_ERROR_STOP=1'], { input: 'BEGIN READ ONLY; ' + query + ' COMMIT;', encoding: 'utf8' }).trim(); }
  /** api 发送认证及清理JSON请求，正文和token仅在内存；不把登录或完整配置响应写入证据。 */
  async function api(method, path, status, body, token = admin) { const response = await fetch(base + path, { method, headers: { 'Content-Type': 'application/json', Connection: 'close', ...(token ? { Authorization: 'Bearer ' + token } : {}) }, body: body === undefined ? undefined : JSON.stringify(body), signal: AbortSignal.timeout(30000) }); assert.equal(response.status, status, path); return status === 204 ? undefined : response.json(); }
  try {
    assert.equal(sql('SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM album),(SELECT count(*)FROM "user"WHERE"isAdmin"=false);'), '0|0|0');
    const credentials = JSON.parse(fs.readFileSync(state + '/admin.json')); admin = (await api('POST', '/api/auth/login', 201, credentials, null)).accessToken;
    for (const [index, item] of bodies.entries()) {
      const response = await fetch(base + '/api/albums', { method: 'POST', headers: { Authorization: 'Bearer ' + admin, 'Content-Type': 'application/json; charset="' + item.charset + '"', Connection: 'close' }, body: Buffer.from(encoded[index], 'base64'), signal: AbortSignal.timeout(30000) });
      assert.equal(response.status, 201, item.charset); const created = await response.json(); assert.match(created.id, /^[0-9a-f-]{36}$/i); ids.push(created.id);
      const selected = { albumName: created.albumName, description: created.description }; records.push({ charset: item.charset, method: 'POST', status: 201, ...selected }); fs.writeFileSync(output + '/http.json', JSON.stringify(records, null, 2)); assert.deepEqual(selected, { albumName: item.body.albumName, description: item.body.description });
      const read = await api('GET', '/api/albums/' + created.id, 200); assert.equal(read.id, created.id); assert.equal(read.assetCount, 0); assert.equal(read.albumName, item.body.albumName); assert.equal(read.description, item.body.description);
      const stored = JSON.parse(sql('SELECT jsonb_build_object(\'albumName\',"albumName",\'description\',description)FROM album WHERE id=\'' + created.id + '\';')); assert.deepEqual(stored, selected);
      records.push({ charset: item.charset, method: 'GET', status: 200, ...selected, exactStoredValueVerified: true }); fs.writeFileSync(output + '/http.json', JSON.stringify(records, null, 2));
    }
  } catch (error) { failure = error.message; }
  finally {
    try {
      if (admin) {
        // 若响应断在已持久化之后，按本轮唯一名称前缀找回相簿；不清理其他用户或其他名称。
        const found = await api('GET', '/api/albums', 200); for (const value of found) if (value.albumName.startsWith(runID + ' ') && !ids.includes(value.id)) ids.push(value.id);
        for (const id of ids) await api('DELETE', '/api/albums/' + id, 204);
        await api('POST', '/api/auth/logout', 200);
      }
      assert.equal(sql('SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM album),(SELECT count(*)FROM "user"WHERE"isAdmin"=false);'), '0|0|0'); cleanup = { ownedAlbumsRemoved: true, noUserOrMediaCreated: true };
    } catch (error) { failure ??= error.message; cleanup = { retainedForReconciliation: true }; }
  }
  const summary = { runID, apiImage: identity.api, requests: records.length, profiles: profiles.length, passed: !failure, failure, cleanup, evidence: output }; fs.writeFileSync(output + '/summary.json', JSON.stringify(summary, null, 2)); results.push({ summary, records }); if (failure) break;
}
const valuesAndPersistenceMatched = results.length === 2 && results.every(value => value.summary.passed) && JSON.stringify(results[0].records) === JSON.stringify(results[1].records);
console.log(JSON.stringify({ runID, results: results.map(value => value.summary), valuesAndPersistenceMatched }, null, 2));
if (!valuesAndPersistenceMatched) process.exitCode = 1;
