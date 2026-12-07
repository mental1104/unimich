/** 独立表单客户端：只用本轮临时账号，比较字段类型/错误数组；对象属性顺序按JSON语义处理。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import http from 'node:http';
import zlib from 'node:zlib';
import { execFileSync } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
const states = process.argv.slice(2); assert.equal(states.length, 2); assert(states.every(value => value.startsWith('/')));
const runID = 'formparser1970-' + Date.now() + '-' + randomBytes(3).toString('hex'), results = [];
const missing = 'email=missing1970%40example.invalid&password=wrong';
const cases = [
  ['valid-missing-user', missing, {}, 401], ['empty', '', {}, 400],
  ['repeated-email', missing + '&email=other%40example.invalid', {}, 400],
  ['repeated-password', missing + '&password=other', {}, 400],
  ['email-brackets', 'email[]=missing1970%40example.invalid&password=wrong', {}, 400],
  ['password-brackets', 'email=missing1970%40example.invalid&password[]=wrong', {}, 400],
  ['invalid-email', 'email=bad&password=wrong', {}, 400],
  ['email-whitespace', 'email=+missing1970%40example.invalid+&password=wrong', {}, 400],
  ['unicode-email', 'email=%E6%B1%89%40example.invalid&password=wrong', {}, 401],
  ['latin1-percent', 'email=%E9%40example.invalid&password=wrong', { 'Content-Type': 'application/x-www-form-urlencoded; charset=iso-8859-1' }, 401],
  ['utf8-invalid-percent', 'email=%E9%40example.invalid&password=wrong', {}, 400],
  ['utf8-bad-percent', 'email=%ZZ%41%40example.invalid&password=wrong', {}, 400],
  ['latin1-bad-percent', 'email=%ZZ%41%40example.invalid&password=wrong', { 'Content-Type': 'application/x-www-form-urlencoded; charset=iso-8859-1' }, 401],
  ['unknown-keys', missing + '&__proto__=bad&constructor=ok', {}, 401],
  ['unsupported-charset', missing, { 'Content-Type': 'application/x-www-form-urlencoded; charset=utf-16le' }, 500],
  ['parameters-over-limit', Array(1001).fill('a=1').join('&'), {}, 500],
].map(([label, body, headers, expected]) => ({ label, body: Buffer.from(body), headers, expected, path: '/api/auth/login' }));
for (const [name, encode] of [['gzip', zlib.gzipSync], ['deflate', zlib.deflateSync], ['br', zlib.brotliCompressSync], ['zstd', zlib.zstdCompressSync]]) cases.push({ label: 'compressed-' + name, path: '/api/auth/login', body: encode(Buffer.from(missing)), headers: { 'Content-Encoding': name }, expected: 401 });
for (const [label, body] of [['backchannel-missing', ''], ['backchannel-repeated', 'logout_token=a&logout_token=b'], ['backchannel-brackets', 'logout_token[]=a']]) cases.push({ label, path: '/api/oauth/backchannel-logout', body: Buffer.from(body), expected: 400 });
cases.push({ label: 'latin1-raw', path: '/api/auth/login', body: Buffer.from('email=é@example.invalid&password=wrong', 'latin1'), headers: { 'Content-Type': 'application/x-www-form-urlencoded; charset=iso-8859-1' }, expected: 401 });
cases.push({ label: 'outer-bracket-fields', path: '/api/auth/login', body: Buffer.from('[email]=missing1970%40example.invalid&[password]=wrong'), expected: 401 });
const exact = Buffer.from(missing + '&padding=' + '"'.repeat(10 * 1024 * 1024 - missing.length - 9));
cases.push({ label: 'exact-limit-expanded-json', path: '/api/auth/login', body: exact, expected: 401 });
cases.push({ label: 'over-byte-limit', path: '/api/auth/login', body: Buffer.concat([exact, Buffer.from('x')]), expected: 500 });
/** canonical 仅排序JSON对象键；数组、标量、错误明细及字段存在性保持不变，不删除不匹配项。 */
function canonical(value) { if (Array.isArray(value)) return value.map(canonical); if (value && typeof value === 'object') return Object.fromEntries(Object.keys(value).sort().map(key => [key, canonical(value[key])])); return value; }
for (const state of states) {
  const identity = JSON.parse(fs.readFileSync(state + '/identity.json'));
  assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(state).digest('hex').slice(0, 10));
  for (const [role, image] of [['api', identity.api], ['worker', identity.worker], ['database', identity.postgres]]) { const value = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-' + role + '-1']))[0]; assert.equal(value.Image, image); assert.equal(value.Config.Labels['com.docker.compose.project'], identity.project); assert(value.Mounts.every(mount => mount.Type === 'volume' && mount.Name.startsWith(identity.project + '_'))); }
  assert(JSON.parse(execFileSync('docker', ['network', 'inspect', identity.project + '_default']))[0].Internal);
  const container = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-api-1']))[0], ip = container.NetworkSettings.Networks[identity.project + '_default'].IPAddress, base = 'http://' + ip + ':2283';
  const output = state + '/runs/' + runID; fs.mkdirSync(output, { recursive: true, mode: 0o700 });
  let admin, user, failure, cleanup; const records = [];
  /** api 仅管理本轮账号；认证响应仅存内存，不把密码或token写入原始协议证据。 */
  async function api(method, path, status, body, token = admin) { const response = await fetch(base + path, { method, headers: { 'Content-Type': 'application/json', ...(token ? { Authorization: 'Bearer ' + token } : {}) }, body: body === undefined ? undefined : JSON.stringify(body), signal: AbortSignal.timeout(30000) }); assert.equal(response.status, status, path); return response.json(); }
  /** form 通过独立HTTP保留原请求体；核验每个ETag和Content-Length对应本端实际字节，再比较JSON语义。 */
  async function form(item, success = false) {
    const response = await new Promise((resolve, reject) => { const request = http.request({ hostname: ip, port: 2283, path: item.path, method: 'POST', headers: { 'Content-Type': 'application/x-www-form-urlencoded', 'Content-Length': item.body.length, 'Accept-Encoding': 'identity', Connection: 'close', ...item.headers } }, incoming => { const chunks = []; incoming.on('data', chunk => chunks.push(chunk)); incoming.on('end', () => resolve({ status: incoming.statusCode, headers: incoming.headers, bytes: Buffer.concat(chunks) })); incoming.on('error', reject); }); request.setTimeout(30000, () => request.destroy(Error('Form response timeout'))); request.on('error', reject); request.end(item.body); });
    const value = JSON.parse(response.bytes);
    assert.equal(response.status, item.expected, item.label);
    assert.equal(Number(response.headers['content-length']), response.bytes.length, item.label + ' length');
    const etag = '"' + response.bytes.length.toString(16) + '-' + createHash('sha1').update(response.bytes).digest('base64url').replaceAll('-', '+').replaceAll('_', '/') + '"';
    assert.equal(response.headers.etag, etag, item.label + ' ETag');
    let evidence = canonical(value);
    const cookieAttributes = (response.headers['set-cookie'] ?? []).map(value => { const [pair, ...attributes] = value.split(';').map(part => part.trim()); return { name: pair.split('=')[0], attributes: attributes.filter(part => !part.startsWith('Expires=')).sort() }; });
    if (success) { assert.equal(value.userId, user.id); assert.equal(value.userEmail, runID + '@example.invalid'); assert(value.accessToken); assert.equal(value.isAdmin, false); evidence = { userEmail: value.userEmail, name: value.name, isAdmin: value.isAdmin, shouldChangePassword: value.shouldChangePassword, isOnboarded: value.isOnboarded, actualUserMatched: true, tokenPresent: true }; }
    records.push({ label: item.label, status: response.status, body: evidence, cookies: cookieAttributes, contentType: response.headers['content-type'], vary: response.headers.vary ?? null, ownRawLengthAndETagVerified: true }); fs.writeFileSync(output + '/http.json', JSON.stringify(records, null, 2));
    return value;
  }
  try {
    const credentials = JSON.parse(fs.readFileSync(state + '/admin.json'));
    admin = (await api('POST', '/api/auth/login', 201, credentials, null)).accessToken;
    const password = randomBytes(24).toString('hex'); user = await api('POST', '/api/admin/users', 201, { email: runID + '@example.invalid', password, name: 'Form 1970', shouldChangePassword: false });
    fs.writeFileSync(output + '/owned-user.json', JSON.stringify({ runID, userID: user.id }));
    for (const item of cases) await form(item);
    const body = Buffer.from(new URLSearchParams({ email: runID + '@example.invalid', password }).toString());
    for (const [label, payload, headers] of [['owned-form-login', body, {}], ['owned-gzip-form-login', zlib.gzipSync(body), { 'Content-Encoding': 'gzip' }]]) { const login = await form({ label, path: '/api/auth/login', body: payload, headers, expected: 201 }, true); await api('POST', '/api/auth/logout', 200, undefined, login.accessToken); }
  } catch (error) { failure = error.message; }
  finally { try { if (user) { await api('DELETE', '/api/admin/users/' + user.id, 200, { force: true }); const end = Date.now() + 30000; while ((await api('GET', '/api/admin/users?withDeleted=true', 200)).some(value => value.id === user.id)) { assert(Date.now() < end, 'Owned user cleanup timeout'); await new Promise(resolve => setTimeout(resolve, 100)); } } if (admin) await api('POST', '/api/auth/logout', 200); cleanup = { ownedUserRemoved: true }; } catch (error) { failure ??= error.message; cleanup = { retainedForReconciliation: true }; } }
  const summary = { runID, apiImage: identity.api, passed: !failure, failure, requests: records.length, cleanup, evidence: output }; fs.writeFileSync(output + '/summary.json', JSON.stringify(summary, null, 2)); results.push({ summary, records }); if (failure) break;
}
const matched = results.length === 2 && results.every(result => result.summary.passed) && JSON.stringify(results[0].records) === JSON.stringify(results[1].records);
console.log(JSON.stringify({ runID, results: results.map(result => result.summary), semanticResponsesAndCookieAttributesMatched: matched }, null, 2));
if (!matched) process.exitCode = 1;
