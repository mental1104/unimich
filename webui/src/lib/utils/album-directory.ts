import type { AlbumCategoryState } from '#lib/queries/album-category.query.ts';
import type { SearchPresetCatalog, SearchPresetFolder } from '#lib/queries/search-preset.query.ts';
import { AlbumSortBy, SortOrder, type AlbumViewSettings } from '#lib/stores/preferences.store.ts';
import { stringToSortOrder, type SmartAlbum } from '#lib/utils/album-utils.ts';
import { orderCards } from '#lib/utils/card-order.ts';
import { normalizeSearchString } from '#lib/utils/string-utils.ts';
import type { AlbumResponseDto } from '@immich/sdk';

export type DirectoryAlbum = AlbumResponseDto | SmartAlbum;
export function smartEntries(catalog?: SearchPresetCatalog): SmartAlbum[] {
  const folders = new Map(catalog?.folders.map((f) => [f.id, f.name.trim()]));
  return (catalog?.presets ?? []).map((preset) => ({
    id: 'smart:' + preset.id,
    albumName: preset.name,
    customGroupName: folders.get(preset.folderId ?? '') ?? '',
    preset,
  }));
}

// 只替换本人目录中已绑定且仍在共享的相簿，收到的共享继续沿用原入口。
export function sharedDirectory(albums: AlbumResponseDto[], smart: SmartAlbum[]) {
  const shared = albums.filter((album) => album.shared);
  const ids = new Set(shared.map(({ id }) => id));
  const rules = smart.filter(({ preset }) => preset.sharedAlbumId && ids.has(preset.sharedAlbumId));
  const mirrors = new Set(rules.map(({ preset }) => preset.sharedAlbumId));
  return { regular: shared.filter(({ id }) => !mirrors.has(id)), smart: rules };
}

export function categoryFor(directory: AlbumCategoryState | undefined, name?: string | null) {
  return directory?.groups.find((g) => g.groupName === (name?.trim() || ''))?.categoryId ?? '';
}

// 旧的普通相簿与智能文件夹共用原名作关联键，重名时仅展示个人目录中的名称。
export function groupLabel(directory: AlbumCategoryState | undefined, key: string) {
  const labels = directory?.labels;
  return labels && Object.hasOwn(labels, key) ? labels[key] : key;
}

export function groupPath(directory: AlbumCategoryState | undefined, key: string, defaultName: string) {
  const parent = categoryFor(directory, key);
  const label = groupLabel(directory, key);
  const category = directory?.categories.find((item) => item.id === parent);
  return category || label !== key ? (category?.name ?? defaultName) + ' / ' + label : label;
}

export function availableGroupKey(keys: string[], label: string) {
  if (!keys.includes(label)) return label;
  for (let i = 2; ; i++) {
    const suffix = ' (' + i + ')';
    const candidate = label.slice(0, 100 - suffix.length).replace(/[\uD800-\uDBFF]$/, '') + suffix;
    if (!keys.includes(candidate)) return candidate;
  }
}

export function albumMatcher(
  query: string,
  directory: AlbumCategoryState | undefined,
  ungrouped: string,
  defaultName: string,
) {
  const term = normalizeSearchString(query.trim());
  return (album: DirectoryAlbum) => {
    if (!term) return true;
    const name = album.customGroupName?.trim() || '';
    const parent = directory?.categories.find((c) => c.id === categoryFor(directory, name));
    return [
      album.albumName,
      'description' in album ? album.description : '',
      groupLabel(directory, name) || ungrouped,
      parent?.name ?? defaultName,
    ].some((value = '') => normalizeSearchString(value).includes(term));
  };
}

// 先按名称将两种来源的分组混排，保留已保存的文件夹相对顺序，未分组始终置底。
export function directoryGroups(
  albums: DirectoryAlbum[],
  folders: SearchPresetFolder[],
  locale: string,
  includeEmpty = false,
) {
  const items = new Map<string, DirectoryAlbum[]>();
  for (const album of albums) {
    const name = album.customGroupName?.trim() || '';
    if (!items.has(name)) items.set(name, []);
    items.get(name)?.push(album);
  }
  const known = new Map(folders.map((f) => [f.name.trim(), f.id]));
  for (const name of known.keys()) if (!items.has(name)) items.set(name, []);
  const ordered = [...known.keys()];
  let index = 0;
  return [...items.keys()]
    .sort((a, b) => (a ? (b ? a.localeCompare(b, locale, { numeric: true }) : -1) : 1))
    .map((key) => {
      const name = known.has(key) ? ordered[index++] : key;
      const entries = items.get(name) ?? [];
      return {
        id: known.get(name) ?? (name ? 'group:' + name : 'ungrouped'),
        name,
        regularOnly: !known.has(name),
        entries,
        count: entries.length,
      };
    })
    .filter((group) => includeEmpty || group.count > 0);
}

export function mixedEntries(
  regular: AlbumResponseDto[],
  smart: SmartAlbum[],
  settings: AlbumViewSettings,
  locale: string,
  custom?: string[],
  metrics?: ReadonlyMap<string, number>,
) {
  const result = [...regular, ...smart];
  if (custom) return orderCards(result, custom);
  if (smart.length === 0) return result;
  const sign = stringToSortOrder(settings.sortOrder) === SortOrder.Desc ? -1 : 1;
  if (settings.sortBy === AlbumSortBy.Title)
    return result.sort((a, b) => sign * a.albumName.localeCompare(b.albumName, locale));
  const value = (entry: DirectoryAlbum) => {
    const album = 'preset' in entry ? entry.preset : entry;
    if (settings.sortBy === AlbumSortBy.DateCreated) return Date.parse(album.createdAt ?? '');
    if (settings.sortBy === AlbumSortBy.DateModified) return Date.parse(album.updatedAt ?? '');
    if ('preset' in entry) return metrics?.get(entry.id) ?? NaN;
    if (settings.sortBy === AlbumSortBy.ItemCount) return entry.assetCount;
    return Date.parse((settings.sortBy === AlbumSortBy.OldestPhoto ? entry.startDate : entry.endDate) ?? '');
  };
  const values = new Map(result.map((entry) => [entry, value(entry)]));
  result.sort((a, b) => {
    const x = values.get(a) ?? NaN,
      y = values.get(b) ?? NaN;
    return Number.isFinite(x) && Number.isFinite(y)
      ? sign * (x - y)
      : Number(Number.isFinite(y)) - Number(Number.isFinite(x));
  });
  return result;
}

// 未标注相簿固定在前，已排序的小标题优先，其余按首次出现的顺序追加。
export function albumSections(entries: DirectoryAlbum[], headings?: Record<string, string>, order: string[] = []) {
  if (!headings) return [{ heading: '', albums: entries }];
  const parts = new Map<string, DirectoryAlbum[]>([['', []]]);
  for (const name of order) parts.set(name, []);
  for (const entry of entries) {
    const heading = headings[entry.id]?.trim() ?? '';
    const albums = parts.get(heading);
    if (albums) albums.push(entry);
    else parts.set(heading, [entry]);
  }
  return [...parts].filter(([, albums]) => albums.length > 0).map(([heading, albums]) => ({ heading, albums }));
}

/**
按左栏顺序展开当前视图。先按原分组名隔离，再复用单组的小标题顺序。
@param entries 已按当前排序方式排列的可见相簿
@param names 左栏分组名，单组只传自身，未传时保留共享页原布局
@param directory 当前账号的目录偏好
@returns 非空分组及各自独立的小标题段
*/
export function albumBlocks(entries: DirectoryAlbum[], names?: string[], directory?: AlbumCategoryState) {
  const buckets = new Map<string, DirectoryAlbum[]>();
  for (const album of entries) {
    const key = names ? album.customGroupName?.trim() || '' : '';
    const bucket = buckets.get(key);
    if (bucket) bucket.push(album);
    else buckets.set(key, [album]);
  }
  return (names ?? ['']).flatMap((name) => {
    const albums = buckets.get(name);
    if (!albums) return [];
    const order =
      name && directory?.headingOrders && Object.hasOwn(directory.headingOrders, name)
        ? directory.headingOrders[name]
        : [];
    const sections = albumSections(albums, name ? directory?.headings : undefined, order);
    return { name, order, sections, visible: sections.map(({ heading }) => heading).filter(Boolean) };
  });
}

/** 在可见分组中查找拖动源和落点。跨组或过期的落点不产生写入。 */
export function albumDrop(blocks: ReturnType<typeof albumBlocks>, source: string, target: string) {
  for (const { name, sections } of blocks) {
    const from = sections.find(({ albums }) => albums.some((album) => album.id === source));
    if (!from) continue;
    const to = sections.find(({ albums }) => albums.some((album) => album.id === target));
    if (!to) return;
    const visible = from === to ? from.albums : sections.flatMap((section) => section.albums);
    return { name, from, to, visible };
  }
}
