/** 独立URI客户端：临时账号和1970元数据夹具，验证一次解码、鉴权前错误及真实ID定位；无原片或生产访问。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import http from 'node:http';
import { createHash, randomBytes, randomUUID } from 'node:crypto';
import { execFileSync } from 'node:child_process';

const states = process.argv.slice(2);
assert.equal(states.length, 2); assert(states.every(value => value.startsWith('/')));
const runID = 'uri1970-' + Date.now() + '-' + randomBytes(3).toString('hex');
const assetID = randomUUID(), results = [], keys = ['a+b', 'a b', '/', '%2F', '%252F', '%', '汉/?#'];
const selected = ['content-type', 'content-length', 'etag', 'vary'];
/** quote 只编码本轮生成的合成身份/键，不接收凭证、不用于任意数据库目标。 */
function quote(value) { return "'" + String(value).replaceAll("'", "''") + "'"; }
/** encoded 将值的每个UTF-8字节转义，确保UUID等原本无需转义的字符也经过路径解码。 */
function encoded(value) { return Array.from(Buffer.from(value), value => '%' + value.toString(16).padStart(2, '0')).join(''); }
for (const state of states) {
  const identity = JSON.parse(fs.readFileSync(state + '/identity.json'));
  assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(state).digest('hex').slice(0, 10));
  for (const [role, image] of [['api', identity.api], ['worker', identity.worker], ['database', identity.postgres]]) {
    const value = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-' + role + '-1']))[0];
    assert.equal(value.Image, image); assert.equal(value.Config.Labels['com.docker.compose.project'], identity.project);
    assert(value.Mounts.every(mount => mount.Type === 'volume' && mount.Name.startsWith(identity.project + '_')));
  }
  assert(JSON.parse(execFileSync('docker', ['network', 'inspect', identity.project + '_default']))[0].Internal);
  const container = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-api-1']))[0], ip = container.NetworkSettings.Networks[identity.project + '_default'].IPAddress;
  const base = 'http://' + ip + ':2283', output = state + '/runs/' + runID;
  fs.mkdirSync(output, { recursive: true, mode: 0o700 });
  const records = [], transportVariations = []; let admin, user, token, inserted = false, failure, cleanup;
  /** sql 只访问本轮已验证的隔离库；写入/删除限定本轮owner、asset及never-written路径，不操作原片。 */
  function sql(query) { return execFileSync('docker', ['exec', '-i', identity.project + '-database-1', 'psql', '-XAtq', '-U', 'postgres', '-d', 'immich', '-v', 'ON_ERROR_STOP=1'], { input: query, encoding: 'utf8' }).trim(); }
  /** api 仅管理本轮临时账号及元数据，认证响应保留在内存；非预期状态立即失败。 */
  async function api(method, path, status, body, auth = admin) {
    const response = await fetch(base + path, { method, headers: { 'Content-Type': 'application/json', ...(auth ? { Authorization: 'Bearer ' + auth } : {}) }, body: body === undefined ? undefined : JSON.stringify(body), signal: AbortSignal.timeout(30000) });
    assert.equal(response.status, status, path); return response.json();
  }
  /** raw 保留原始请求目标和响应字节，仅返回内存中的授权响应，不记录令牌。 */
  async function raw(method, path, auth, headers = {}, body) {
    return new Promise((resolve, reject) => {
      const request = http.request({ hostname: ip, port: 2283, method, path, headers: { Accept: 'application/json', 'Accept-Encoding': 'identity', Connection: 'close', ...(auth ? { Authorization: 'Bearer ' + auth } : {}), ...(body === undefined ? {} : { 'Content-Length': Buffer.byteLength(body) }), ...headers } }, response => {
        const chunks = []; response.on('data', chunk => chunks.push(chunk)); response.on('error', reject);
        response.on('end', () => resolve({ status: response.statusCode, headers: Object.fromEntries(selected.map(name => [name, response.headers[name] ?? null])), body: Buffer.concat(chunks).toString() }));
      });
      request.setTimeout(15000, () => request.destroy(Error('URI HTTP timeout'))); request.on('error', reject); request.end(body);
    });
  }
  /** record 在断言前保存完整观察，使失败样本仍可核对；onlyCanonical表示本端动态用户与正常路径严格相同。 */
  function record(label, response, onlyCanonical = false) { records.push({ label, ...(onlyCanonical ? { status: response.status, equalToCanonicalUser: true } : response) }); fs.writeFileSync(output + '/http.json', JSON.stringify(records, null, 2)); }
  try {
    assert.equal(sql('SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM "user"WHERE"isAdmin"=false);'), '0|0');
    const credentials = JSON.parse(fs.readFileSync(state + '/admin.json'));
    admin = (await api('POST', '/api/auth/login', 201, credentials, null)).accessToken;
    const password = randomBytes(24).toString('hex');
    user = await api('POST', '/api/admin/users', 201, { email: runID + '@example.invalid', password, name: 'URI 1970', shouldChangePassword: false });
    token = (await api('POST', '/api/auth/login', 201, { email: runID + '@example.invalid', password }, null)).accessToken;
    fs.writeFileSync(output + '/owned-fixtures.json', JSON.stringify({ runID, assetID, userID: user.id }));
    const originalPath = '/data/' + runID + '/never-written.jpg';
    sql(`INSERT INTO asset(id,"ownerId",type,"originalPath","originalFileName","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm",visibility)VALUES(${quote(assetID)},${quote(user.id)},'IMAGE',${quote(originalPath)},'uri1970.jpg','1970-01-02','1970-01-02','1970-01-02',decode('${createHash('sha1').update(assetID).digest('hex')}','hex'),'sha1','timeline');`); inserted = true;
    // INSERT指定1970时间，避免UPDATE的原触发器自动更新时间；本专项验证HTTP读取/解码，不伪称元数据由HTTP创建。
    for (const [index, key] of keys.entries()) sql(`INSERT INTO asset_metadata("assetId",key,value,"updatedAt")VALUES(${quote(assetID)},${quote(key)},${quote(JSON.stringify({ synthetic1970: index }))}::jsonb,'1970-01-02T00:00:00Z');`);
    for (const [index, key] of keys.entries()) {
      for (const [variant, path] of [['key', '/api/assets/' + assetID + '/metadata/' + encodeURIComponent(key)], ['id-and-key', '/api/ASSETS/' + encoded(assetID) + '/METADATA/' + encoded(key) + '/']]) {
        const response = await raw('GET', path, token); record('metadata-' + index + '-' + variant, response);
        assert.equal(response.status, 200); const value = JSON.parse(response.body); assert.equal(value.key, key); assert.deepEqual(value.value, { synthetic1970: index });
      }
    }
    const plus = await raw('GET', '/api/assets/' + assetID + '/metadata/a+b', token); record('literal-plus', plus); assert.equal(JSON.parse(plus.body).key, 'a+b');
    const canonical = await raw('GET', '/api/users/' + user.id, token); assert.equal(canonical.status, 200); assert.equal(JSON.parse(canonical.body).id, user.id);
    for (const [label, path] of [['encoded-user-id', '/api/users/' + encoded(user.id)], ['encoded-user-id-case-slash', '/api/USERS/' + encoded(user.id) + '/']]) {
      const response = await raw('GET', path, token); assert.deepEqual(response, canonical, label); record(label, response, true);
    }
    for (const rawParam of ['%C0%AF', '%ED%A0%80', '%F0%90%80', '%FF', '%E1%80', '%80']) {
      for (const [variant, path] of [['matched', '/api/assets/' + rawParam + '/original'], ['unknown', '/api/not-found/' + rawParam + '/foo']]) {
        for (const method of ['GET', 'HEAD', 'PUT']) {
          const response = await raw(method, path); record(method + '-' + variant + '-' + rawParam, response); assert.equal(response.status, 400);
          if (method !== 'HEAD') assert.equal(JSON.parse(response.body).message, "Failed to decode param '" + rawParam + "'");
        }
      }
    }
    for (const value of ['%2F', '%252F', '%25', '%61bc', 'a+b', '%E6%B1%89']) {
      const response = await raw('GET', '/api/assets/' + value + '/original'); record('anonymous-valid-' + value, response); assert.equal(response.status, 401);
    }
    const before = await raw('GET', '/api/assets/%FF/original', null, { 'Content-Type': 'application/json' }, '{'); record('JSON-before-URI', before); assert.equal(before.status, 400); assert(!JSON.parse(before.body).message.startsWith('Failed to decode'));
    for (const value of ['%', '%GG']) {
      const response = await raw('GET', '/api/assets/' + value + '/original'); assert.equal(response.status, 400);
      transportVariations.push({ path: '/api/assets/' + value + '/original', ...response });
    }
    fs.writeFileSync(output + '/transport-variations.json', JSON.stringify(transportVariations, null, 2));
  } catch (error) { failure = error.message; }
  finally {
    try {
      if (inserted) sql(`DELETE FROM asset WHERE id=${quote(assetID)}AND"ownerId"=${quote(user.id)}AND"originalPath"=${quote('/data/' + runID + '/never-written.jpg')};`);
      if (user) { await api('DELETE', '/api/admin/users/' + user.id, 200, { force: true }); const end = Date.now() + 30000; while (sql(`SELECT count(*)FROM "user"WHERE id=${quote(user.id)};`) !== '0') { assert(Date.now() < end, 'Owned user cleanup timeout'); await new Promise(resolve => setTimeout(resolve, 100)); } }
      if (admin) await api('POST', '/api/auth/logout', 200);
      assert.equal(sql('SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM "user"WHERE"isAdmin"=false);'), '0|0'); cleanup = { ownedUserAndAssetRemoved: true, noMediaFileCreated: true };
    } catch (error) { failure ??= error.message; cleanup = { retainedForReconciliation: true }; }
  }
  const summary = { runID, apiImage: identity.api, requests: records.length, passed: !failure, failure, cleanup, evidence: output, transportMalformedPercentCases: transportVariations.length };
  fs.writeFileSync(output + '/summary.json', JSON.stringify(summary, null, 2)); results.push({ summary, records }); if (failure) break;
}
const responseParity = results.length === 2 && results.every(value => value.summary.passed) && JSON.stringify(results[0].records) === JSON.stringify(results[1].records);
console.log(JSON.stringify({ runID, results: results.map(value => value.summary), responseParity, comparisonRule: 'Metadata/errors: full response bytes and selected headers; dynamic user: exact equality to its own canonical response; malformed percent transport responses separately retained, only status 400 required' }, null, 2));
if (!responseParity) process.exitCode = 1;
