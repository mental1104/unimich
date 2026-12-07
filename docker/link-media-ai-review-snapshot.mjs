import assert from 'node:assert/strict';
import { readFileSync, writeFileSync } from 'node:fs';
import { gunzipSync } from 'node:zlib';

/** 将同次导出的内部资产标识接到当前账号的私有审阅快照。 */
const [snapshotPath, rowsPath, outputPath] = process.argv.slice(2);
const html = readFileSync(snapshotPath, 'utf8');
const encoded = html.match(/id="snapshot" type="application\/octet-stream">([^<]+)/u)?.[1];
assert.ok(encoded, 'Missing review snapshot');
const snapshot = JSON.parse(gunzipSync(Buffer.from(encoded, 'base64')));
const rows = readFileSync(rowsPath, 'utf8').trim().split('\n').map((row) => JSON.parse(row));
assert.equal(snapshot.at, rows.find((row) => row.kind === 'snapshot')?.capturedAt);
const assetKeys = new Map();
const uuid = /^[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}$/iu;

/** @param id 同一次查询的内部资产 UUID。@returns 原快照使用的展示编号。 */
function key(id) {
  if (!id) return null;
  assert.match(id, uuid);
  if (!assetKeys.has(id)) assetKeys.set(id, `M${String(assetKeys.size + 1).padStart(5, '0')}`);
  return assetKeys.get(id);
}

for (const [profile, records] of [['photo', snapshot.photos], ['video', snapshot.videos]]) {
  const reviewed = rows.filter((row) => row.kind === 'review' && row.profile === profile);
  assert.equal(reviewed.length, records.length);
  for (const [index, row] of reviewed.entries()) {
    assert.equal(key(row.id), records[index].assetKey);
    assert.equal(row.summary, records[index].summary);
    assert.equal(row.analyzedAt, records[index].analyzedAt);
  }
}
const groups = rows.filter((row) => row.kind === 'group');
assert.equal(groups.length, snapshot.groups.length);
for (const [index, row] of groups.entries()) {
  const group = snapshot.groups[index];
  assert.equal(row.relation, group.relation);
  assert.equal(key(row.representative), group.representativeAssetKey);
  assert.deepEqual(row.members.map(({ id }) => key(id)), group.members.map(({ assetKey }) => assetKey));
}

const bridge = `
// 独立页面继续使用展示编号；只有 Immich 内嵌视图提供跳转。
const reviewAssetIds = ${JSON.stringify(Object.fromEntries([...assetKeys].map(([id, alias]) => [alias, id])))};
const parentOrigin = new URL(location.href).origin;
let queuedReviewAsset;

/** 向主页面请求打开当前媒体，具体导航和权限由 Immich 处理。 */
function reviewAction(actions, label, assetKey, action, quote) {
  const assetId = reviewAssetIds[assetKey];
  if (!assetId) return;
  const button = document.createElement('button');
  button.className = 'quiet tiny';
  button.textContent = label;
  button.addEventListener('click', () => parent.postMessage({
    type: 'immich-media-review-action', assetId, action, quote: String(quote ?? '').slice(0, 1000),
  }, parentOrigin));
  actions.append(button);
}

/** 从当前显示的记录提取评语，追问针对具体评分项。 */
function attachReviewActions() {
  if (parent === window || !data) return;
  const detail = get('detail');
  if (!detail) return;
  const addHeaderActions = () => {
    const actions = document.createElement('div');
    actions.className = 'actions more';
    detail.querySelector('.detail-header')?.after(actions);
    return actions;
  };
  if (state.tab === 'photo') {
    const row = keyed.get(state.photo.id);
    if (!row) return;
    const actions = addHeaderActions();
    reviewAction(actions, '打开原片', row.assetKey, 'open');
    reviewAction(actions, '追问这张评审', row.assetKey, 'ask', row.result.keeper?.reason ?? row.summary);
    const editing = row.result.editing;
    const quote = [editing?.crop, editing?.tonalRecovery, editing?.color].filter(Boolean).join('。');
    reviewAction(actions, '按建议查看后期工作台', row.assetKey, 'edit', quote || row.summary);
    for (const element of detail.querySelectorAll('.d-row')) {
      const subject = element.querySelector('h3')?.textContent;
      const key = Object.keys(labels).find((item) => labels[item] === subject);
      const reason = row.result[key]?.reason;
      if (reason) {
        const actions = document.createElement('div');
        actions.className = 'actions more';
        element.parentElement?.append(actions);
        reviewAction(actions, '追问这条依据', row.assetKey, 'ask', subject + '：' + reason);
      }
    }
  } else if (state.tab === 'group') {
    const group = data.groups.find((item) => item.groupKey === state.group.id);
    detail.querySelectorAll('.member .actions').forEach((actions, index) => {
      const member = group?.members[index];
      if (!member) return;
      reviewAction(actions, '打开原片', member.assetKey, 'open');
      if (group.relation !== 'exact_duplicate' && member.selectionReason) {
        reviewAction(actions, '追问取舍', member.assetKey, 'ask', member.selectionReason);
      }
    });
  } else if (state.tab === 'video') {
    reviewAction(addHeaderActions(), '在 Immich 打开视频', state.video.id, 'open');
  }
}

/** 回跳优先选中单件评审，只有分组记录时定位到包含该资产的组。 */
function selectReviewAsset(assetId) {
  const assetKey = Object.keys(reviewAssetIds).find((alias) => reviewAssetIds[alias] === assetId);
  const row = keyed.get(assetKey);
  if (!row) {
    const group = assetKey && data.groups.find((item) => item.members.some((member) => member.assetKey === assetKey));
    if (group) {
      state.tab = 'group';
      Object.assign(state.group, { search: group.groupKey, kind: group.relation, accept: '', id: group.groupKey, page: 0 });
      render();
      return;
    }
    state.tab = 'photo';
    render();
    const note = document.createElement('p');
    note.className = 'empty';
    note.textContent = '这张照片目前不在评审快照里。';
    view.prepend(note);
    return;
  }
  state.tab = row.profile;
  Object.assign(state[row.profile], { search: assetKey, id: assetKey, page: 0 });
  if (row.profile === 'photo') Object.assign(state.photo, { genre: '', focus: '', image: false });
  render();
}

const renderReview = render;
render = () => { renderReview(); attachReviewActions(); };
const startReview = start;
start = async () => {
  await startReview();
  if (queuedReviewAsset) selectReviewAsset(queuedReviewAsset);
};
window.addEventListener('message', (event) => {
  if (event.source !== parent || event.origin !== parentOrigin || event.data?.type !== 'immich-media-review-select') return;
  if (typeof event.data.assetId !== 'string') return;
  if (data) selectReviewAsset(event.data.assetId);
  else queuedReviewAsset = event.data.assetId;
});
`;

const anchor = "root.addEventListener('click',click);";
assert.equal(html.split(anchor).length, 2);
writeFileSync(outputPath, html.replace(anchor, () => bridge + anchor), { mode: 0o600, flag: 'wx' });
