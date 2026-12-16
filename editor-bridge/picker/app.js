const $ = (id) => document.getElementById(id);
const selected = new Map();
const items = new Map();
let next,
  filter,
  review = false,
  busy = false,
  request,
  target;
async function api(path, body, signal) {
  const response = await fetch(
    path,
    body
      ? {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body),
          signal,
        }
      : {},
  );
  if (!response.ok) throw new Error(await response.text());
  return response;
}
function sync() {
  const n = selected.size;
  $('count').textContent = n ? '已选 ' + n + ' 项' : '未选素材';
  $('clear').disabled = $('send').disabled = !n || busy;
  $('only').disabled = !n && !review;
  $('only').textContent = review ? '返回图库' : '查看已选';
  $('more').hidden = review || !next;
  $('heading').textContent = review ? '已选素材' : filter?.Query ? '搜索结果' : '最近拍摄';
  const indexes = new Map([...selected.keys()].map((id, i) => [id, i + 1]));
  for (const tile of $('grid').children) {
    const index = indexes.get(tile.dataset.id);
    tile.setAttribute('aria-pressed', String(!!index));
    tile.lastChild.textContent = index || '';
    tile.disabled = busy || tile.dataset.unsupported === 'true';
  }
}
function render(append = false) {
  if (!append) $('grid').replaceChildren();
  const displayed = new Set(Array.from($('grid').children, (tile) => tile.dataset.id));
  for (const item of (review ? selected : items).values()) {
    if (displayed.has(item.ID)) continue;
    const tile = document.createElement('button');
    tile.className = 'tile';
    tile.dataset.id = item.ID;
    tile.dataset.unsupported = String(!item.Supported);
    const image = new Image();
    image.loading = 'lazy';
    image.alt = '';
    image.src = 'thumb/' + encodeURIComponent(item.ID);
    image.onerror = () => {
      image.alt = '缩略图不可用，请检查 asset.view 权限';
    };
    const name = document.createElement('b');
    name.textContent = tile.title = item.OriginalFileName;
    const meta = document.createElement('small');
    meta.textContent = item.Supported
      ? [
          item.IsFavorite ? '★' : '',
          item.Type === 'VIDEO' ? '视频' : '照片',
          item.FileCreatedAt.slice(0, 10),
          item.Width ? item.Width + '×' + item.Height : '',
        ]
          .filter(Boolean)
          .join(' · ')
      : '暂不支持此格式';
    tile.append(image, name, meta, document.createElement('i'));
    tile.onclick = () => {
      if (selected.has(item.ID)) selected.delete(item.ID);
      else if (selected.size < 500) selected.set(item.ID, item);
      else {
        $('result').textContent = '每次最多 500 项';
        return;
      }
      if (review) {
        if (!selected.size) review = false;
        render();
      } else sync();
    };
    $('grid').append(tile);
  }
  sync();
}
async function search(page = 1) {
  request?.abort();
  const current = (request = new AbortController());
  if (page === 1) {
    review = false;
    filter = {
      Query: $('query').value.trim(),
      Album: $('album').value,
      Type: $('type').value,
      Favorite: $('favorite').checked,
    };
    items.clear();
    next = null;
    render();
  }
  $('more').disabled = true;
  $('status').textContent = '正在读取图库…';
  try {
    const data = await (await api('search', { ...filter, Page: page }, current.signal)).json();
    if (current !== request) return;
    for (const item of data.Items || []) items.set(item.ID, item);
    next = Number(data.NextPage) || null;
    $('status').textContent = items.size ? '' : '没有匹配的素材';
    render(page > 1);
  } catch (e) {
    if (!current.signal.aborted) $('status').textContent = e.message;
  } finally {
    if (current === request) $('more').disabled = false;
  }
}
$('filters').onsubmit = (e) => {
  e.preventDefault();
  search();
};
for (const id of ['album', 'favorite', 'type']) $(id).onchange = () => search();
$('more').onclick = () => search(next);
$('only').onclick = () => {
  review = !review;
  render();
};
$('clear').onclick = () => {
  selected.clear();
  review = false;
  render();
};
$('send').onclick = async () => {
  busy = true;
  sync();
  $('result').textContent = target === 'resolve' ? '正在引用 NAS 原片…' : '正在下载所选原片并校验，请保留窗口…';
  try {
    const dir = await (await api('send', [...selected.keys()])).text();
    $('result').textContent =
      (target === 'resolve' ? '在目标素材箱点击「工作区 → 脚本 → Unimich」。' : '照片已交给 Affinity。') +
      '素材目录 ' +
      dir;
    if (target === 'affinity') {
      selected.clear();
      review = false;
    }
    render();
  } catch (e) {
    $('result').textContent = e.message;
  } finally {
    busy = false;
    sync();
  }
};
target = await (await api('target')).text();
$('target').textContent = target === 'resolve' ? 'DaVinci Resolve' : 'Affinity';
$('send').textContent = '发送到 ' + (target === 'resolve' ? 'Resolve' : 'Affinity');
if (target === 'affinity') {
  $('type').value = 'IMAGE';
  $('type').disabled = true;
}
search();
try {
  for (const album of (await (await api('albums')).json()) || [])
    $('album').add(new Option(album.AlbumName, album.ID));
} catch (e) {
  $('note').textContent = e.message;
}
