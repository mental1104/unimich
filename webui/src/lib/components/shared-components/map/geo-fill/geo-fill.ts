import type { GeoPhoto, GeoPoint, GeoWindow } from '#lib/queries/geo-fill.query.ts';

export type LocatedPhoto = GeoPhoto & GeoPoint;
const minute = 60_000;
const day = 1440 * minute;

// 服务器的 UTC 瞬间和拍摄地墙上时间共同决定时区，不能借用浏览器当前时区。
export function captureClock(photo: GeoPhoto, minutes: number) {
  const instant = Date.parse(photo.takenAt);
  const wall = Date.parse(photo.localDateTime.slice(0, 19) + 'Z');
  const offset = Math.round((wall - instant) / minute) * minute;
  const match = instant + minutes * minute;
  const local = match + offset;
  const midnight = Math.floor(local / day) * day - offset;
  return {
    match,
    local: new Date(local).toISOString().slice(0, 16),
    range: {
      from: new Date(midnight - day).toISOString(),
      until: new Date(midnight + 2 * day).toISOString(),
    } satisfies GeoWindow,
  };
}

export function validPoint(photo: Partial<GeoPoint>): photo is GeoPoint {
  return (
    typeof photo.latitude === 'number' &&
    Math.abs(photo.latitude) <= 90 &&
    typeof photo.longitude === 'number' &&
    Math.abs(photo.longitude) <= 180 &&
    (photo.latitude !== 0 || photo.longitude !== 0)
  );
}

export function located(photo: GeoPhoto): photo is LocatedPhoto {
  return validPoint(photo);
}

export function references(photos: GeoPhoto[]) {
  return photos
    .filter((p): p is LocatedPhoto => located(p) && !p.batch && !p.embedded && Number.isFinite(Date.parse(p.takenAt)))
    .sort((a, b) => Date.parse(a.takenAt) - Date.parse(b.takenAt));
}

export function metres(a: GeoPoint, b: GeoPoint) {
  const toRad = Math.PI / 180;
  const half = (angle: number) => Math.sin((angle * toRad) / 2) ** 2;
  const h =
    half(a.latitude - b.latitude) +
    Math.cos(a.latitude * toRad) * Math.cos(b.latitude * toRad) * half(a.longitude - b.longitude);
  return Math.round(12_742_000 * Math.asin(Math.sqrt(Math.min(1, h))));
}

export function matchReferences(sorted: LocatedPhoto[], instant: number) {
  const afterIndex = sorted.findIndex((photo) => Date.parse(photo.takenAt) > instant);
  const before = afterIndex === 0 ? undefined : sorted.at(afterIndex === -1 ? -1 : afterIndex - 1);
  const after = afterIndex === -1 ? undefined : sorted[afterIndex];
  if (!before || !after) return { before, after };
  const distance = metres(before, after);
  const earlier = instant - Date.parse(before.takenAt);
  const later = Date.parse(after.takenAt) - instant;
  // 一侧缺失、时间跨度大或相距太远时绝不自动落点，也不做线性插值。
  const suggestion =
    distance <= 100 && Math.max(earlier, later) <= 30 * minute ? (earlier <= later ? before : after) : undefined;
  return { before, after, distance, suggestion };
}

export const maxBatchSize = 200;

// 跨时区往返会出现重复日期，每个标题只勾选其下已加载的一段照片。
export function dayGroups(photos: GeoPhoto[]) {
  const headers = new Map<number, string[]>();
  let ids: string[] = [];
  let previous: string | undefined;
  for (const [index, photo] of photos.entries()) {
    const day = photo.localDateTime.slice(0, 10);
    if (day !== previous) {
      previous = day;
      ids = [];
      headers.set(index, ids);
    }
    ids.push(photo.id);
  }
  return headers;
}

// 选区使用稳定的照片 ID。跨页追加和范围勾选都不能让未勾选的预览照片混入批次。
export function selectionRange(photos: GeoPhoto[], target: string, anchor?: string) {
  const start = anchor ? photos.findIndex((p) => p.id === anchor) : -1;
  const end = photos.findIndex((p) => p.id === target);
  if (end === -1) return [];
  if (start < 0) return [target];
  return photos.slice(Math.min(start, end), Math.max(start, end) + 1).map((p) => p.id);
}

export function updateSelection(selected: ReadonlySet<string>, ids: string[], add: boolean) {
  const next = new Set(selected);
  for (const id of ids) {
    if (add) next.add(id);
    else next.delete(id);
  }
  // 服务端按单批事务确认。超限时保留原选择，不能悄悄截断或分成部分成功的多批。
  return next.size > maxBatchSize ? undefined : next;
}

// 分组仅用于用户显式勾选的批量确认。无机型时不把未知来源相互关联。
export function photoGroup(photos: GeoPhoto[], index: number, splits: ReadonlySet<string>) {
  const target = photos[index];
  if (!target?.camera?.trim()) return target ? [target] : [];
  let start = index,
    end = index;
  function adjacent(left: number) {
    const a = photos[left],
      b = photos[left + 1];
    return (
      a &&
      b &&
      a.camera === b.camera &&
      !splits.has(b.id) &&
      a.localDateTime.slice(0, 10) === b.localDateTime.slice(0, 10) &&
      Math.abs(Date.parse(a.takenAt) - Date.parse(b.takenAt)) <= 10 * minute
    );
  }
  while (
    start > 0 &&
    adjacent(start - 1) &&
    end - start < maxBatchSize - 1 &&
    Math.abs(Date.parse(photos[start - 1].takenAt) - Date.parse(target.takenAt)) <= 30 * minute
  )
    start--;
  while (
    end + 1 < photos.length &&
    adjacent(end) &&
    end - start < maxBatchSize - 1 &&
    Math.abs(Date.parse(photos[end + 1].takenAt) - Date.parse(photos[start].takenAt)) <= 30 * minute
  )
    end++;
  return photos.slice(start, end + 1);
}

export function coordinates(point: GeoPoint) {
  return point.latitude.toFixed(5) + ', ' + point.longitude.toFixed(5);
}
