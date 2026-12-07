/** 比较同轮公开合成夹具的完整响应摘要及选定协议头；不归一化正文，不接受跨轮随机分享键。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';

const directories = process.argv.slice(2);
assert.equal(directories.length, 2, 'Expected source and candidate evidence directories');
const summaries = directories.map(directory => JSON.parse(fs.readFileSync(directory + '/summary.json')));
assert.equal(summaries[0].runID, summaries[1].runID, 'Fixtures must belong to the same run');
for (const summary of summaries) {
  assert.equal(summary.passed, true);
  assert.equal(summary.cleanup.ownedRowsUsersAlbumsSharesRemoved, true);
  assert.equal(summary.cleanup.publicFixtureVolumeRemoved, true);
  assert.equal(summary.cleanup.composeAndModeRestored, true);
}
const responses = directories.map(directory => JSON.parse(fs.readFileSync(directory + '/http.json')));
const cookies = directories.map(directory => JSON.parse(fs.readFileSync(directory + '/proxy-cookies.json')));
assert.deepEqual(cookies[1], cookies[0], 'Proxy cookie attributes must match without normalizing Secure');
assert.equal(responses[0].length, responses[1].length);
const labels = new Set();
for (let index = 0; index < responses[0].length; index++) {
  const reference = responses[0][index];
  assert(!labels.has(reference.label), 'Duplicate response label');
  labels.add(reference.label);
  assert.deepEqual(responses[1][index], reference, reference.label);
}
console.log(JSON.stringify({ runID: summaries[0].runID, matched: responses[0].length, proxyCookieCases: cookies[0].length, completeBodyDigestsAndSelectedHeaders: true, cleanupVerified: true }, null, 2));
