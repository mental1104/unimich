/** 独立HTTP客户端对照全局JSON解析；请求仅指向只读或不存在路径，不创建账号、资产或会话。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import http from 'node:http';
import zlib from 'node:zlib';
import { execFileSync } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
const states = process.argv.slice(2);
assert.equal(states.length, 2);
assert(states.every(state => state.startsWith('/')));
const runID = 'jsonparser1970-' + Date.now() + '-' + randomBytes(3).toString('hex');
const reference = JSON.parse(fs.readFileSync(new URL('../../go-api/internal/transport/httpapi/testdata/original-json-parser.json', import.meta.url)));
const cases = [];
// 冻结UTF-16/32组件的配对Unicode样本另经真实HTTP验证；仅GET公开ping，避免把HTML构建差异混入解码比较。
const wideReference = JSON.parse(fs.readFileSync(new URL('../../go-api/internal/transport/httpapi/testdata/original-json-wide-charset.json', import.meta.url)));
for (const item of wideReference.cases) cases.push({ label: 'wide-' + item.label, path: '/api/server/ping', body: Buffer.from(item.dataBase64, 'base64'), headers: { 'Content-Type': 'application/json; charset="' + item.charset + '"' }, expected: item.expectedStatus });
for (const label of ['16-be-auto-no-bom-2', '32-be-auto-no-bom-2', 'utf-7-encoded-2-false', 'utf-7-imap-encoded-2-false']) {
  const item = wideReference.cases.find(item => item.label === label); assert(item);
  for (const [encoding, encode] of [['gzip', zlib.gzipSync], ['deflate', zlib.deflateSync], ['br', zlib.brotliCompressSync], ['zstd', zlib.zstdCompressSync]]) cases.push({ label: 'wide-compressed-' + label + '-' + encoding, path: '/api/server/ping', body: encode(Buffer.from(item.dataBase64, 'base64')), headers: { 'Content-Type': 'application/json; charset="' + item.charset + '"', 'Content-Encoding': encoding }, expected: 200 });
}
for (const [index, item] of reference.cases.entries()) if (item.messageJSON !== null) for (const path of ['/api/server/ping', '/auth/login', '/index.html']) cases.push({ label: 'syntax-' + index + '-' + path, path, body: Buffer.from(item.input), expected: 400 });
for (const [name, encode] of [['gzip', zlib.gzipSync], ['deflate', zlib.deflateSync], ['br', zlib.brotliCompressSync], ['zstd', zlib.zstdCompressSync]]) {
  cases.push({ label: 'compressed-broken-' + name, path: '/api/server/ping', body: encode(Buffer.from('{')), headers: { 'Content-Encoding': name }, expected: 400 });
  cases.push({ label: 'compressed-valid-' + name, path: '/api/server/ping', body: encode(Buffer.from('{}')), headers: { 'Content-Encoding': name }, expected: 200 });
}
for (const [name, body, headers, expected] of [
  ['charset-latin1', Buffer.from('{}'), { 'Content-Type': 'application/json; charset=latin1' }, 500],
  ['charset-utf-16le', Buffer.from('{', 'utf16le'), { 'Content-Type': 'application/json; charset=utf-16le' }, 400],
  ['broken-gzip', Buffer.from('broken'), { 'Content-Encoding': 'gzip' }, 500],
  ['unknown-encoding', Buffer.from('{}'), { 'Content-Encoding': 'unknown' }, 500],
  ['utf8-incomplete-three-byte', Buffer.from([0x5b, 0xe1, 0x80]), {}, 400],
  ['utf8-incomplete-four-byte', Buffer.from([0x5b, 0xf0, 0x90, 0x80]), {}, 400],
  ['utf8-invalid-surrogate', Buffer.from([0x5b, 0xed, 0xa0, 0x80]), {}, 400],
  ['over-limit', Buffer.from('{"x":"' + 'x'.repeat(10 * 1024 * 1024) + '"}'), {}, 500],
  ['inflated-over-limit', zlib.gzipSync('{"x":"' + 'x'.repeat(10 * 1024 * 1024) + '"}'), { 'Content-Encoding': 'gzip' }, 500],
]) cases.push({ label: name, path: '/api/server/ping', body, headers, expected });
const results = [];
// 原fresh在JSON响应中同样让ETag优先于日期；完整no-cache才拒绝命中，不把其他指令子串当强制刷新。
for (const method of ['GET', 'HEAD']) cases.push({ label: 'conditional-etag-priority-' + method, path: '/api/server/ping', method, body: Buffer.from('{}'), headers: { 'If-None-Match': '*', 'If-Modified-Since': 'synthetic-invalid' }, expected: 304 });
cases.push({ label: 'conditional-cache-substring', path: '/api/server/ping', body: Buffer.from('{}'), headers: { 'If-None-Match': '*', 'Cache-Control': 'synthetic-no-cache' }, expected: 304 });
cases.push({ label: 'form-valid-global', path: '/api/server/ping', body: Buffer.from('a=1&a=2'), headers: { 'Content-Type': 'application/x-www-form-urlencoded' }, expected: 200 });
cases.push({ label: 'form-web-parameter-limit', path: '/auth/login', body: Buffer.from(Array(1001).fill('a=1').join('&')), headers: { 'Content-Type': 'application/x-www-form-urlencoded' }, expected: 500 });
for (const [label, path, body, expected] of [
  ['head-valid-json', '/api/server/ping', '{}', 200],
  ['head-malformed-json', '/api/server/ping', '{', 400],
  ['head-web-malformed', '/auth/login', '{', 400],
  ['head-authentication', '/api/users/00000000-0000-4000-8000-000000000001/profile-image', '{}', 401],
  ['head-missing', '/api/synthetic-not-a-route', '{}', 404],
]) cases.push({ label, path, method: 'HEAD', body: Buffer.from(body), expected });
const selected = ['content-type', 'content-length', 'etag', 'vary', 'content-encoding'];
for (const state of states) {
  const identity = JSON.parse(fs.readFileSync(state + '/identity.json'));
  assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(state).digest('hex').slice(0, 10));
  const container = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-api-1']))[0];
  assert.equal(container.Image, identity.api); assert.equal(container.Config.Labels['com.docker.compose.project'], identity.project);
  assert(container.Mounts.every(mount => mount.Type === 'volume' && mount.Name.startsWith(identity.project + '_')));
  assert(JSON.parse(execFileSync('docker', ['network', 'inspect', identity.project + '_default']))[0].Internal);
  const ip = container.NetworkSettings.Networks[identity.project + '_default'].IPAddress;
  const output = state + '/runs/' + runID; fs.mkdirSync(output, { recursive: true, mode: 0o700 });
  const records = []; let failure;
  try {
    for (const item of cases) {
      const response = await new Promise((resolve, reject) => {
        const request = http.request({ hostname: ip, port: 2283, path: item.path, method: item.method ?? 'GET', headers: { 'Content-Type': 'application/json', 'Content-Length': item.body.length, 'Accept-Encoding': 'gzip', Connection: 'close', ...item.headers } }, incoming => {
          const chunks = []; incoming.on('data', chunk => chunks.push(chunk)); incoming.on('end', () => resolve({ status: incoming.statusCode, headers: Object.fromEntries(selected.map(name => [name, incoming.headers[name] ?? null])), body: Buffer.concat(chunks) })); incoming.on('error', reject);
        });
        request.setTimeout(15000, () => request.destroy(Error('Parser HTTP timeout'))); request.on('error', reject); request.end(item.body);
      });
      records.push({ label: item.label, path: item.path, status: response.status, expected: item.expected, headers: response.headers, body: response.body.toString('utf8') });
      fs.writeFileSync(output + '/http.json', JSON.stringify(records, null, 2));
      assert.equal(response.status, item.expected, item.label);
    }
  } catch (error) { failure = error.message; }
  const summary = { runID, apiImage: identity.api, requests: records.length, parserStatusesPassed: !failure, failure, evidence: output, noOwnedWritesPerformed: true };
  fs.writeFileSync(output + '/summary.json', JSON.stringify(summary, null, 2)); results.push({ summary, records });
  if (failure) break;
}
const parserDifferences = [], successfulResponseDifferences = [];
if (results.length === 2 && results.every(result => result.summary.parserStatusesPassed)) {
  for (let index = 0; index < cases.length; index++) {
    const source = results[0].records[index], candidate = results[1].records[index];
    if (JSON.stringify(source) !== JSON.stringify(candidate)) (source.status === 200 ? successfulResponseDifferences : parserDifferences).push({ label: source.label, source, candidate });
  }
}
const comparison = { runID, results: results.map(result => result.summary), compared: results.length === 2 ? Math.min(results[0].records.length, results[1].records.length) : 0, parserDifferences, successfulResponseDifferences, parserAssertionsPassed: results.length === 2 && results.every(result => result.summary.parserStatusesPassed) && parserDifferences.length === 0, fullHTTPParity: results.length === 2 && results.every(result => result.summary.parserStatusesPassed) && parserDifferences.length === 0 && successfulResponseDifferences.length === 0 };
console.log(JSON.stringify(comparison, null, 2));
if (!comparison.fullHTTPParity) process.exitCode = 1;
