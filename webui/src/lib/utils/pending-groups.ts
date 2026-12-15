import type { SearchPreset } from '#lib/queries/search-preset.query.ts';
import type { SearchPresetConditions } from '#lib/utils/search-presets.ts';
import { DateTime } from 'luxon';

type Position = { latitude?: number; longitude?: number };
export type PendingPhoto = Position & {
  id: string;
  originalPath: string;
  originalFileName: string;
  type: 'IMAGE' | 'VIDEO';
  fileCreatedAt: string;
  make?: string;
  model?: string;
  city?: string;
};
export type AlbumDay = Position & { id: string; name: string; start: string; end: string };
export type VisualMatch = { id: string; presetId: string; score: number; margin: number };
export type GroupKind = 'directory' | 'prefix' | 'album' | 'event' | 'source';
export type PendingGroup = {
  kind: GroupKind;
  key: string;
  title: string;
  detail: string;
  items: PendingPhoto[];
  albumId?: string;
  preset?: SearchPreset;
  conditions?: SearchPresetConditions;
};

export const parentPath = (p: PendingPhoto) => p.originalPath.slice(0, Math.max(0, p.originalPath.lastIndexOf('/')));
const hour = 3_600_000;
const day = 24 * hour;

// 与服务端 forkGeo 共用球面距离和米制半径。没有定位的照片不能按零距离处理。
function hasLocation(p: Position): p is Required<Position> {
  return (
    typeof p.latitude === 'number' &&
    typeof p.longitude === 'number' &&
    Math.abs(p.latitude) <= 90 &&
    Math.abs(p.longitude) <= 180
  );
}
function distance(a: Position, b: Position) {
  if (!hasLocation(a) || !hasLocation(b)) return;
  const rad = Math.PI / 180;
  const h =
    Math.sin(((b.latitude - a.latitude) * rad) / 2) ** 2 +
    Math.cos(a.latitude * rad) * Math.cos(b.latitude * rad) * Math.sin(((b.longitude - a.longitude) * rad) / 2) ** 2;
  return 12_742_017.6 * Math.asin(Math.sqrt(Math.min(h, 1)));
}

function literalDirectory(path: string) {
  return (
    path.startsWith('/') &&
    !path.includes('*') &&
    !path.includes('\0') &&
    path
      .slice(1)
      .split('/')
      .every((part) => part !== '' && part !== '.' && part !== '..')
  );
}
function canRepair(p: SearchPreset) {
  const { directory, fileName, mediaType } = p.conditions;
  return (
    !p.sharedAlbumId &&
    p.countsAsOrganized !== false &&
    directory &&
    literalDirectory(directory.path) &&
    (!fileName || (fileName.values.length > 0 && fileName.values.every(Boolean))) &&
    (!mediaType || mediaType === 'image') &&
    Object.keys(p.conditions).every((k) => ['directory', 'fileName', 'mediaType'].includes(k))
  );
}
export function repairTargets(presets: SearchPreset[]) {
  return presets.filter((preset) => canRepair(preset));
}
export function gameCode(p: SearchPreset) {
  const rule = p.conditions.fileName;
  if (rule?.operator === 'startsWith' && rule.values.length === 1 && /^\d{3,10}_$/.test(rule.values[0]))
    return rule.values[0];
}

function gameCapture(name: string) {
  return (
    /^\d{14}_\d+\.[a-z]+$/i.test(name) &&
    DateTime.fromFormat(name.slice(0, 14), 'yyyyMMddHHmmss', { zone: 'utc' }).toFormat('yyyyMMddHHmmss') ===
      name.slice(0, 14)
  );
}

export function correctionAction(item: PendingPhoto, preset: SearchPreset) {
  const { directory, fileName } = preset.conditions;
  if (
    !directory ||
    !canRepair(preset) ||
    item.type !== 'IMAGE' ||
    item.originalFileName.includes('/') ||
    item.originalFileName.startsWith('.')
  )
    return;
  const source = parentPath(item);
  if (!literalDirectory(source)) return;
  const physicalName = item.originalPath.slice(source.length + 1);
  if (!physicalName || physicalName.startsWith('.') || physicalName.includes('/')) return;
  const extension = (name: string) => name.slice(name.lastIndexOf('.')).toLowerCase();
  if (extension(physicalName) !== extension(item.originalFileName)) return;
  if (source === directory.path || (directory.recursive && source.startsWith(directory.path + '/'))) {
    if (physicalName === item.originalFileName && gameCode(preset) && gameCapture(physicalName)) return 'prefix';
    return;
  }
  const name = physicalName.toLowerCase();
  if (
    !fileName ||
    fileName.values.some((v) =>
      fileName.operator === 'contains' ? name.includes(v.toLowerCase()) : name[fileName.operator](v.toLowerCase()),
    )
  )
    return 'directory';
}

// 时间戳本身不能证明归属。只比较同一层目录里至少有两个不同游戏编号的照片。
export function gameCandidates(items: PendingPhoto[], targets: SearchPreset[]) {
  const dirs = new Map<string, Map<string, SearchPreset>>();
  for (const p of repairTargets(targets)) {
    const code = gameCode(p);
    if (!code) continue;
    const path = p.conditions.directory!.path;
    if (!dirs.has(path)) dirs.set(path, new Map());
    dirs.get(path)!.set(code, p);
  }
  const batches = new Map<string, string[]>();
  const seen = new Set<string>();
  for (const item of items) {
    const rules = dirs.get(parentPath(item));
    if (!rules || rules.size < 2 || seen.has(item.id)) continue;
    const seed = rules.values().next().value;
    if (!seed || correctionAction(item, seed) !== 'prefix') continue;
    if (!batches.has(seed.id)) batches.set(seed.id, []);
    batches.get(seed.id)!.push(item.id);
    seen.add(item.id);
  }
  return batches;
}

function indexDays(albums: AlbumDay[]) {
  const days = new Map<number, { album: AlbumDay; start: number; end: number }[]>();
  for (const album of albums) {
    const start = Date.parse(album.start) - hour;
    const end = Date.parse(album.end) + hour;
    if (!Number.isFinite(start) || !Number.isFinite(end) || end - start < 2 * hour || end - start > day + 2 * hour)
      continue;
    // 服务端按 UTC 日聚合。前后一小时可能跨越午夜，不能只查起始日。
    for (let key = Math.floor(start / day); key <= Math.floor(end / day); key++) {
      if (!days.has(key)) days.set(key, []);
      days.get(key)!.push({ album, start, end });
    }
  }
  return days;
}

// 目录名按完整路径段或文件名中的独立词匹配。前缀、后缀先按字面量分桶，
// 不在每张照片上遍历全部相簿，也不把常见扩展名当作移入某目录的依据。
function directoryCandidates(targets: SearchPreset[]) {
  const index = new Map<string, Set<SearchPreset>>();
  const contains = new Map<string, SearchPreset[]>();
  function put(key: string, p: SearchPreset) {
    if (!index.has(key)) index.set(key, new Set());
    index.get(key)!.add(p);
  }
  for (const p of targets) {
    const { directory, fileName } = p.conditions;
    if (!fileName) {
      const term = directory!.path.split('/').at(-1)!.toLowerCase();
      if (term.length >= 2 && /\p{L}/u.test(term)) put('dir:' + term, p);
      continue;
    }
    for (const value of fileName.values) {
      const v = value.toLowerCase();
      if (v.length < 3) continue;
      if (fileName.operator === 'startsWith') put('start:' + v.slice(0, 3), p);
      else if (fileName.operator === 'endsWith') {
        if (!/^\.[a-z0-9]+$/.test(v)) put('end:' + v.slice(-3), p);
      } else {
        if (!contains.has(v)) contains.set(v, []);
        contains.get(v)!.push(p);
      }
    }
  }
  return (dir: string, name: string) => {
    const candidates = new Set<SearchPreset>();
    function collect(key: string) {
      for (const p of index.get(key) ?? []) candidates.add(p);
    }
    collect('start:' + name.slice(0, 3));
    collect('end:' + name.slice(-3));
    for (const part of dir.toLowerCase().split('/')) collect('dir:' + part);
    const stem = name.slice(0, name.includes('.') ? name.lastIndexOf('.') : name.length);
    collect('dir:' + stem);
    for (const part of stem.split(/[\s._-]+/)) collect('dir:' + part);
    for (const [term, rules] of contains) if (name.includes(term)) for (const rule of rules) candidates.add(rule);
    return candidates;
  };
}

function eventGroup(items: PendingPhoto[]): PendingGroup | undefined {
  if (items.length < 3) return;
  const first = items.at(-1)!;
  const last = items[0];
  const start = DateTime.fromISO(first.fileCreatedAt),
    end = DateTime.fromISO(last.fileCreatedAt);
  if (!start.isValid || !end.isValid) return;
  const title = [start.toFormat('yyyy-MM-dd'), items.find((p) => p.city)?.city].filter(Boolean).join(' · ');
  const detail = start.toFormat('HH:mm') + ' – ' + end.toFormat(start.hasSame(end, 'day') ? 'HH:mm' : 'MM-dd HH:mm');
  // 保存的时段按秒填写，查询截止到这一秒的第 999 毫秒。极少数微秒时间要向上取整才能包含末张。
  const until = /\.999\d*[1-9]\d*(?:Z|[+-]\d\d:\d\d)$/.test(last.fileCreatedAt) ? end.plus({ seconds: 1 }) : end;
  const conditions: SearchPresetConditions = {
    takenAfter: start.toFormat("yyyy-MM-dd'T'HH:mm:ssZZ"),
    takenBefore: until.toFormat("yyyy-MM-dd'T'HH:mm:ssZZ"),
  };
  // 仅当整组都有定位且范围紧凑时附加圆形条件，避免相机照片在保存后消失。
  if (hasLocation(first)) {
    let radius = 0;
    for (const item of items) {
      radius = Math.max(radius, distance(first, item) ?? Infinity);
      if (radius > 5000) break;
    }
    if (radius <= 5000) conditions.geo = [first.latitude, first.longitude, Math.max(100, Math.ceil(radius) + 1)];
  }
  return { key: 'event:' + first.id, kind: 'event', title, detail, items, conditions };
}

export function pendingGroups(
  items: PendingPhoto[],
  albums: AlbumDay[],
  targets: SearchPreset[],
  visual: Map<string, VisualMatch>,
) {
  const groups = new Map<string, PendingGroup>();
  function add(
    item: PendingPhoto,
    kind: GroupKind,
    id: string,
    init: () => Omit<PendingGroup, 'kind' | 'key' | 'items'>,
  ) {
    const key = kind + ':' + id;
    let group = groups.get(key);
    if (!group) {
      group = { ...init(), key, kind, items: [] };
      groups.set(key, group);
    }
    group.items.push(item);
  }
  const days = indexDays(albums);
  const presets = repairTargets(targets);
  const byId = new Map(presets.map((p) => [p.id, p]));
  const candidates = directoryCandidates(presets);
  let event: PendingPhoto[] = [];
  let located: PendingPhoto | undefined;
  function finish() {
    const group = eventGroup(event);
    if (group) groups.set(group.key, group);
    event = [];
    located = undefined;
  }
  // 页面切换期间可能重读同一资产。先按 ID 去重，允许同一张图出现在不同用途的分组中。
  const unique = new Map<string, PendingPhoto>();
  const times = new Map<string, number>();
  for (const item of items) {
    unique.set(item.id, item);
    const stamp = Date.parse(item.fileCreatedAt);
    times.set(item.id, Number.isFinite(stamp) ? stamp : -Infinity);
  }
  const stamp = (item: PendingPhoto) => times.get(item.id)!;
  for (const item of [...unique.values()].sort((a, b) => stamp(b) - stamp(a))) {
    const time = stamp(item);
    if (Number.isFinite(time)) {
      const pos = located && distance(item, located);
      const gap = event.length > 0 ? stamp(event.at(-1)!) - time : 0;
      if (
        event.length > 0 &&
        (gap > (pos !== undefined && pos <= 2000 ? 4 : 2) * hour ||
          (pos !== undefined && pos > 30_000) ||
          stamp(event[0]) - time > 12 * hour)
      )
        finish();
      if (hasLocation(item)) located = item;
      event.push(item);
      const seen = new Set<string>();
      for (const { album, start, end } of days.get(Math.floor(time / day)) ?? []) {
        if (seen.has(album.id) || time < start || time > end) continue;
        const d = distance(album, item);
        if (d !== undefined && d > 5000) continue;
        seen.add(album.id);
        add(item, 'album', album.id, () => ({ title: album.name, detail: '', albumId: album.id }));
      }
    }
    const dir = parentPath(item);
    const name = item.originalFileName.toLowerCase();
    const match = visual.get(item.id);
    const best = match && byId.get(match.presetId);
    if (
      match &&
      match.id === item.id &&
      match.score > 0 &&
      match.margin > 0 &&
      best &&
      dir === best.conditions.directory?.path &&
      correctionAction(item, best) === 'prefix'
    ) {
      add(item, 'prefix', best.id, () => ({ title: best.name, detail: gameCode(best)!, preset: best }));
    }
    if (item.type === 'IMAGE' && presets.length > 0) {
      for (const p of candidates(dir, name)) {
        if (correctionAction(item, p) === 'directory')
          add(item, 'directory', p.id, () => ({ title: p.name, detail: p.conditions.directory!.path, preset: p }));
      }
    }
    if (literalDirectory(dir) && !/\/upload\/[^/]+\/[0-9a-f]{2}\/[0-9a-f]{2}$/i.test(dir)) {
      add(item, 'source', 'dir:' + dir, () => ({
        title: dir.split('/').at(-1)!,
        detail: dir,
        conditions: { directory: { path: dir, recursive: false } },
      }));
    }
    const model = item.model?.trim();
    if (model)
      add(item, 'source', 'device:' + model, () => ({ title: model, detail: item.make ?? '', conditions: { model } }));
    const prefix = /^(\d{3,10}_(?=\d{14}_)|[\p{L}][\p{L}_ -]{1,35})(?=\d)/u.exec(item.originalFileName)?.[1]?.trimEnd();
    if (prefix)
      add(item, 'source', 'file:' + prefix.toLowerCase(), () => ({
        title: prefix + '…',
        detail: '',
        conditions: { fileName: { operator: 'startsWith', values: [prefix] } },
      }));
  }
  finish();
  const result = [...groups.values()].filter((g) => g.kind !== 'source' || g.items.length >= 3);
  for (const g of result)
    if (g.kind === 'prefix') g.items.sort((a, b) => visual.get(b.id)!.margin - visual.get(a.id)!.margin);
  return result.sort((a, b) => b.items.length - a.items.length || stamp(b.items[0]) - stamp(a.items[0]));
}
