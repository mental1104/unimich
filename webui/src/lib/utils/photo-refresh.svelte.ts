import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
import { eventManager, type PhotoChange } from '#lib/managers/event-manager.svelte.ts';
import { handlePromiseError } from '#lib/utils.ts';
import type { AssetResponseDto } from '@immich/sdk';
import { onMount, untrack } from 'svelte';
import { SvelteMap } from 'svelte/reactivity';

// 大图浏览期间保持导航顺序，退出时按每张照片最后一次成功写入的值统一处理。
export function onPhotoChanges(refresh: (changes: Map<string, PhotoChange>) => void | Promise<void>) {
  let pending = $state.raw(new SvelteMap<string, PhotoChange>());
  onMount(() =>
    eventManager.on({
      PhotosChanged: (ids, patch) => {
        for (const id of ids) pending.set(id, { ...pending.get(id), ...patch });
      },
    }),
  );
  $effect(() => {
    if (pending.size === 0 || assetViewerManager.isViewing) return;
    const changes = pending;
    pending = new SvelteMap();
    untrack(() => handlePromiseError(Promise.resolve(refresh(changes))));
  });
}

export function applyPhotoChanges(assets: AssetResponseDto[], changes: Map<string, PhotoChange>) {
  for (const asset of assets) {
    const patch = changes.get(asset.id);
    if (!patch) continue;
    if (patch.isFavorite !== undefined) asset.isFavorite = patch.isFavorite;
    if (patch.rating !== undefined) asset.exifInfo = { ...asset.exifInfo, rating: patch.rating };
  }
}

export function leavesPhotoFilter(changes: Map<string, PhotoChange>, ratings?: string, favorite?: boolean) {
  const allowed = ratings?.split(',');
  for (const { rating, isFavorite, dateChanged } of changes.values()) {
    // 时间改动可能影响日期分组、排序和智能相簿成员，按原查询重新加载。
    if (dateChanged) return true;
    if (rating !== undefined && allowed && !allowed.includes(String(rating ?? 0))) return true;
    if (isFavorite !== undefined && favorite !== undefined && isFavorite !== favorite) return true;
  }
  return false;
}

// 仅评分时可直接判定哪些照片离开相簿筛选。混合编辑仍交给原查询处理。
export function ratingRemovals(changes: Map<string, PhotoChange>, ratings?: string, required?: number | null) {
  const allowed = ratings?.split(',');
  const removed: string[] = [];
  for (const [id, { rating, dateChanged, isFavorite }] of changes) {
    if (rating === undefined || dateChanged || isFavorite !== undefined) return;
    if ((required === undefined || rating === required) && (!allowed || allowed.includes(String(rating ?? 0))))
      continue;
    removed.push(id);
  }
  return removed;
}
