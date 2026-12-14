import { collectionLoader } from '#lib/queries/collection.query.ts';
import { FramingError, type FramingEntry } from '#lib/queries/framing.query.ts';
import { AssetTypeEnum, AssetVisibility, getAssetInfo, getBaseUrl, type AssetResponseDto } from '@immich/sdk';

export async function readPortraitAlbum(albumId: string, owner: string, signal: AbortSignal) {
  // 固定主题用原集合的完整顺序。不能拿复盘精选或轮换封面的子集代替。
  const collection = collectionLoader([albumId], '', false);
  const members = new Map<string, boolean>();
  for (let page = 1; ; page++) {
    const { assets } = await collection.page(page, signal);
    const before = members.size;
    for (const item of assets.items) {
      members.set(item.id, isPhoto(item, owner));
    }
    if (!assets.hasNext) break;
    if (before === members.size) throw new FramingError(409);
  }

  const ids = [...members].filter(([, eligible]) => eligible).map(([id]) => id);
  const entries = new Map<string, FramingEntry>();
  for (let offset = 0; offset < ids.length; offset += 200) {
    const batch = ids.slice(offset, offset + 200);
    const response = await fetch(getBaseUrl() + '/fork/framing/batch', {
      method: 'POST',
      credentials: 'include',
      cache: 'no-store',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ids: batch }),
      signal,
    });
    if (!response.ok) throw new FramingError(response.status);
    const { items }: { items: FramingEntry[] } = await response.json();
    const expected = new Set(batch);
    for (const item of items) {
      if (!expected.delete(item.id)) throw new FramingError(409);
      entries.set(item.id, item);
    }
  }
  return {
    entries: ids.flatMap((id) => entries.get(id) ?? []),
    unavailable: [...members.keys()].filter((id) => !entries.has(id)),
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
