<script lang="ts">
  import { offlinePlaces } from '#lib/managers/offline-places.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { GeoFillError, geoFillMutation, type GeoPhoto } from '#lib/queries/geo-fill.query.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { combine } from '#lib/utils/offline-places.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { createMutation } from '@tanstack/svelte-query';
  import { onDestroy } from 'svelte';
  import { t } from 'svelte-i18n';
  import { SvelteMap } from 'svelte/reactivity';
  import { coordinates, located } from './geo-fill.ts';

  let {
    photos,
    writing = $bindable(),
    onClose,
  }: { photos: GeoPhoto[]; writing: boolean; onClose: (completed: string[]) => void } = $props();
  const mutation = createMutation(geoFillMutation, () => queryClient);
  const status = new SvelteMap<
    string,
    'geo_fill_written' | 'geo_fill_conflict' | 'geo_fill_unsupported' | 'geo_fill_save_failed'
  >();
  let stopped = false;
  onDestroy(() => {
    stopped = true;
  });
  const done = $derived([...status].filter(([, state]) => state === 'geo_fill_written').map(([id]) => id));
  async function write() {
    if (writing || status.size > 0) return;
    writing = true;
    try {
      // 逐张提交，状态不明时保留本张结果，禁止自动重发。
      for (const { id, batch } of photos) {
        if (stopped) break;
        if (!batch) {
          status.set(id, 'geo_fill_conflict');
          continue;
        }
        try {
          await mutation.mutateAsync([{ action: 'embed', data: { id, batch } }]);
          status.set(id, 'geo_fill_written');
        } catch (error) {
          const code = error instanceof GeoFillError ? error.status : 0;
          status.set(
            id,
            code === 409 ? 'geo_fill_conflict' : code === 400 ? 'geo_fill_unsupported' : 'geo_fill_save_failed',
          );
        }
      }
    } finally {
      writing = false;
    }
  }
</script>

<div class="review">
  <h2>{$t('geo_fill_review', { values: { count: photos.length } })}</h2>
  <p>{$t('geo_fill_embed_hint')}</p>
  <div class="list">
    {#each photos as photo (photo.id)}
      {const result = $derived(status.get(photo.id))}
      <div class="item">
        <img src={getAssetMediaUrl({ id: photo.id, size: AssetMediaSize.Thumbnail })} loading="lazy" alt="" />
        <div>
          <strong>{photo.fileName}</strong>
          {#if located(photo)}
            {const place = $derived(offlinePlaces.describe(photo, true))}
            {#if place.title}<p>{combine(place.title, place.subtitle)}</p>{/if}
            <p>{coordinates(photo)}</p>
          {/if}
          {#if result}<span class:failed={result !== 'geo_fill_written'}>{$t(result)}</span>{/if}
        </div>
      </div>
    {/each}
  </div>
  {#if writing}
    <p role="status">
      {$t('geo_fill_progress', { values: { current: Math.min(status.size + 1, photos.length), count: photos.length } })}
    </p>
  {:else if status.size}
    <p role="status">{$t('geo_fill_result', { values: { ok: done.length, failed: status.size - done.length } })}</p>
  {/if}
  <div class="buttons">
    <button type="button" disabled={writing} onclick={() => onClose(done)}
      >{status.size > 0 ? $t('done') : $t('cancel')}</button
    >
    {#if status.size === 0 || writing}<button
        type="button"
        class="write"
        data-testid="geo-fill-embed"
        disabled={writing}
        onclick={write}>{$t('geo_fill_write')}</button
      >{/if}
  </div>
</div>

<style>
  .review {
    height: 100%;
    display: flex;
    flex-direction: column;
    gap: 12px;
    overflow: auto;
  }
  h2 {
    font-weight: 600;
    font-size: 17px;
  }
  p {
    font-size: 13px;
    color: var(--gf-muted);
  }
  .list {
    overflow: auto;
    min-height: 85px;
    flex: 1;
  }
  .item {
    display: flex;
    gap: 12px;
    align-items: center;
    padding-block: 10px;
    border-bottom: 1px solid var(--gf-line);
  }
  img {
    width: 65px;
    height: 54px;
    object-fit: cover;
    border-radius: 9px;
    background: var(--gf-subtle);
  }
  strong {
    font-size: 14px;
    font-weight: 550;
    overflow-wrap: anywhere;
  }
  span {
    font-size: 13px;
    color: var(--gf-accent);
  }
  .failed {
    color: var(--gf-before);
  }
  .buttons {
    display: flex;
    gap: 8px;
    justify-content: flex-end;
  }
  button {
    padding: 10px 15px;
    border-radius: 11px;
    font-weight: 550;
    cursor: pointer;
    background: var(--gf-subtle);
  }
  button.write {
    background: #1165de;
    color: white;
  }
  button:disabled {
    opacity: 0.6;
    cursor: wait;
  }
</style>
