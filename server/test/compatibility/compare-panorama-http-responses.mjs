/** 对照两端独立全景HTTP证据；参数为原版和Go的绝对运行目录。
 * 相同合成UUID由运行器分配；仅轮询次数可变，媒体字节摘要、清单正文和错误字段均参与比较。
 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
const paths = process.argv.slice(2);
assert.equal(paths.length, 2);
/** read 从path读取本轮JSON证据；不访问运行容器或真实媒体。 */
function read(path, file) {
  assert(path.startsWith('/'));
  return JSON.parse(fs.readFileSync(path + '/' + file));
}
const summaries = paths.map(path => read(path, 'summary.json'));
for (const value of summaries) {
  assert.equal(value.assertionsPassed, true);
  assert.equal(value.realSDKMP4Verified, true);
  assert.equal(value.cleanup.assetsUsersKeysLinksAndFilesRemoved, true);
  assert.equal(value.cleanup.environmentRestored, true);
}
assert.equal(summaries[0].runID, summaries[1].runID);
const responses = paths.map(path => read(path, 'http.json'));
const rows = responses.map(items => items.filter(row => !row.label.startsWith('poll-')));
for (const items of rows) assert.equal(new Set(items.map(row => row.label)).size, items.length);
assert.deepEqual(rows[1].map(row => row.label), rows[0].map(row => row.label));
const headers = ['content-type', 'cache-control', 'vary', 'content-length', 'content-range', 'accept-ranges', 'content-disposition'];
for (let index = 0; index < rows[0].length; index++) {
  const original = rows[0][index], candidate = rows[1][index];
  for (const field of ['label', 'method', 'path', 'status', 'expectedStatus', 'request', 'response']) {
    assert.deepEqual(candidate[field], original[field], original.label + ': ' + field);
  }
  // 文件产物时间不同会改变弱ETag和Last-Modified；各端自己的条件请求已由运行器验证。
  for (const header of headers) assert.equal(candidate.headers[header], original.headers[header], original.label + ': ' + header);
}
for (const items of responses) {
  const polls = items.filter(row => row.label === 'poll-real-mp4');
  assert(polls.length > 0);
  assert.equal(polls.at(-1).response.state, 'ready');
  for (const row of polls) {
    assert.equal(row.status, 200);
    assert(['processing', 'ready'].includes(row.response.state));
  }
}
const proof = {
  kind: 'panorama_http_response_comparison', passed: true, runID: summaries[0].runID,
  apiImages: summaries.map(value => value.apiImage), stableResponsesCompared: rows[0].length,
  pollingRequestsEach: responses.map(items => items.length - rows[0].length), comparedHeaders: headers,
  realSDKMP4BytesEqual: true, hlsServing: 'Real synthetic MPEG-TS and valid preseeded playlists',
  gpuGenerationExercised: false, cleanupVerified: true,
};
fs.writeFileSync(paths[1] + '/comparison.json', JSON.stringify(proof, null, 2));
console.log(JSON.stringify(proof, null, 2));
