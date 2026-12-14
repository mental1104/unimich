import { FramingError, type FramingEntry } from '#lib/queries/framing.query.ts';
import { AssetTypeEnum, AssetVisibility, getAssetInfo, getBaseUrl, type AssetResponseDto } from '@immich/sdk';

const batchSize = 200;
const pointKinds = new Set(['person', 'silhouette', 'face', 'eye']);

export async function readPortraitTheme(
  seed: number,
  signal: AbortSignal,
  onProgress: (done: number, total: number) => void,
) {
  // 只取当前账号可见的完整人像 ID，同分时维持本轮随机顺序，不按加载完成先后排序。
  const options = {
    method: 'POST',
    credentials: 'include',
    cache: 'no-store',
    headers: { 'Content-Type': 'application/json' },
    signal,
  } as const;
  const response = await fetch(getBaseUrl() + '/fork/search/explore', {
    ...options,
    body: JSON.stringify({ mode: 'ids', theme: 'portrait', seed }),
  });
  if (!response.ok) throw new FramingError(response.status);
  const { ids, total }: { ids: string[]; total: number } = await response.json();
  signal.throwIfAborted();
  if (!Array.isArray(ids) || ids.length !== total || new Set(ids).size !== total) throw new FramingError(409);
  onProgress(0, total);
  const entries = new Map<string, FramingEntry>();
  let offset = 0;
  let done = 0;
  async function worker() {
    while (offset < total) {
      signal.throwIfAborted();
      const batch = ids.slice(offset, offset + batchSize);
      offset += batch.length;
      const result = await fetch(getBaseUrl() + '/fork/framing/batch', {
        ...options,
        body: JSON.stringify({ ids: batch }),
      });
      if (!result.ok) throw new FramingError(result.status);
      const { items }: { items: FramingEntry[] } = await result.json();
      signal.throwIfAborted();
      const expected = new Set(batch);
      for (const item of items) {
        if (!expected.delete(item.id)) throw new FramingError(409);
        // 列表只保留定位所需的点。打开单张时另取当前版本的姿态等详情。
        if (item.analysis && Array.isArray(item.analysis.points)) {
          item.analysis.points = item.analysis.points.filter((point) => pointKinds.has(point.kind));
        }
        entries.set(item.id, item);
      }
      done += batch.length;
      onProgress(done, total);
    }
  }
  await Promise.all([worker(), worker()]);
  // 缺少光圈、快门等拍摄信息时复盘接口不返回点位，仍保留可浏览的专题成员。
  return {
    entries: ids.flatMap((id) => entries.get(id) ?? []),
    unavailable: ids.filter((id) => !entries.has(id)),
  };
}

function isPhoto(item: AssetResponseDto, owner: string) {
  return (
    item.ownerId === owner &&
    item.type === AssetTypeEnum.Image &&
    item.visibility === AssetVisibility.Timeline &&
    !item.isTrashed
  );
}

export async function portraitPair(ids: string[], owner: string, signal: AbortSignal) {
  return Promise.all(
    ids.map(async (id) => {
      const asset = await getAssetInfo({ id }, { signal });
      if (asset.id !== id || !isPhoto(asset, owner)) throw new FramingError(409);
      return asset;
    }),
  );
}
