<script lang="ts">
  import SavedSearchEditor from '#lib/modals/SavedSearchEditor.svelte';
  import { addAssetsToAlbumsMutation, getAllAlbumsQuery } from '#lib/queries/album.query.ts';
  import { executeMutation, queryClient } from '#lib/queries/client.ts';
  import { getRuleSizeQuery, type PendingAnalysis } from '#lib/queries/pending.query.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import type { PendingGroup } from '#lib/utils/pending-groups.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { Button, Icon, modalManager, toastManager } from '@immich/ui';
  import { mdiArrowLeft, mdiChevronLeft, mdiChevronRight } from '@mdi/js';
  import { t } from 'svelte-i18n';
  import { SvelteSet } from 'svelte/reactivity';
  import PendingRepair from './PendingRepair.svelte';

  let {
    analysis,
    group,
    done,
    back,
    hide,
    refresh,
    busy = $bindable(),
  }: {
    analysis: PendingAnalysis;
    group: PendingGroup;
    done: SvelteSet<string>;
    back: () => void;
    hide: () => void;
    refresh: () => void;
    busy: boolean;
  } = $props();
  const items = $derived(group.items.filter((item) => !done.has(item.id)));
  let index = $state(0);
  const item = $derived(items[Math.min(index, items.length - 1)]);
  const size = 36;
  const start = $derived(Math.floor(index / size) * size);
  const selected = new SvelteSet<string>();
  const total = $derived(group.conditions ? queryClient.query(getRuleSizeQuery(group.conditions)) : undefined);
  function remove(ids: string[]) {
    for (const id of ids) {
      done.add(id);
      selected.delete(id);
    }
    if (items.length === 0) back();
    else index = Math.min(index, items.length - 1);
  }
  async function create() {
    if (busy || !group.conditions) return;
    busy = true;
    try {
      const id = await modalManager.show(SavedSearchEditor, {
        initialName: group.title.slice(0, 100),
        conditions: group.conditions,
        folders: analysis.folders,
        countsAsOrganized: group.kind === 'event',
      });
      if (id) refresh();
    } finally {
      busy = false;
    }
  }
  async function add() {
    const albumId = group.albumId;
    if (!albumId || selected.size === 0 || busy) return;
    busy = true;
    try {
      const albums = await queryClient.query({
        ...getAllAlbumsQuery({ isOwned: true, isShared: false }),
        staleTime: 0,
      });
      if (albums.every((a) => !(a.id === albumId && a.albumName === group.title) || a.shared)) {
        toastManager.warning($t('pending_album_changed'));
        return;
      }
      const results = await executeMutation(addAssetsToAlbumsMutation, {
        albumIds: [albumId],
        assetIds: [...selected],
      });
      if (Array.isArray(results)) remove(results.filter((r) => r.success || r.error === 'duplicate').map((r) => r.id));
    } catch {
      toastManager.warning($t('pending_album_changed'));
    } finally {
      busy = false;
    }
  }
</script>

<div class="mb-3 flex flex-wrap items-center gap-2">
  <Button size="small" variant="ghost" leadingIcon={mdiArrowLeft} onclick={back} disabled={busy}
    >{$t('pending_groups')}</Button
  >
  <h2 class="min-w-0 truncate text-lg font-semibold" title={group.title}>{group.title}</h2>
  <span class="text-sm tabular-nums">{$t('collection_count', { values: { count: items.length } })}</span>
  <button
    type="button"
    class="ms-auto text-sm text-immich-primary hover:underline dark:text-immich-dark-primary"
    onclick={hide}
    disabled={busy}>{$t('pending_hide')}</button
  >
</div>
{#if item}
  <div class="grid items-start gap-5 lg:grid-cols-[minmax(0,1fr)_minmax(19rem,28rem)]">
    <div class="min-w-0">
      <div class="flex h-[min(46vh,32rem)] items-center justify-center overflow-hidden rounded-xl bg-black/95">
        <img
          class="size-full object-contain"
          src={getAssetMediaUrl({ id: item.id, size: AssetMediaSize.Preview })}
          alt={item.originalFileName}
        />
      </div>
      <div class="my-2 flex items-center justify-between gap-2">
        <button
          class="rounded-full p-2 hover:bg-immich-primary/10 disabled:opacity-40"
          type="button"
          aria-label={$t('previous')}
          disabled={busy || index === 0}
          onclick={() => index--}><Icon icon={mdiChevronLeft} /></button
        >
        <span class="text-sm tabular-nums">{index + 1} / {items.length}</span>
        <button
          class="rounded-full p-2 hover:bg-immich-primary/10 disabled:opacity-40"
          type="button"
          aria-label={$t('next')}
          disabled={busy || index === items.length - 1}
          onclick={() => index++}><Icon icon={mdiChevronRight} /></button
        >
      </div>
    </div>
    <div class="min-w-0 space-y-3 text-sm">
      <p class="break-all text-gray-600 dark:text-gray-300">{item.originalPath}</p>
      <p>{[new Date(item.fileCreatedAt).toLocaleString(), item.city, item.model].filter(Boolean).join(' · ')}</p>
      {#if group.kind === 'prefix'}<p>{$t('pending_prefix_hint')}</p>
      {:else if group.kind === 'directory'}<p>{$t('pending_dir_hint')}</p>
      {:else if group.albumId}
        <p>{$t('pending_album_hint')}</p>
        <div class="flex flex-wrap items-center gap-2">
          <label class="flex items-center gap-1">
            <input
              type="checkbox"
              disabled={busy}
              checked={selected.has(item.id)}
              onchange={() => (selected.has(item.id) ? selected.delete(item.id) : selected.add(item.id))}
            />
            {$t('pending_pick')}
          </label>
          <Button size="small" onclick={add} disabled={busy || selected.size === 0}
            >{$t('add_to_album_item_count', { values: { count: selected.size } })}</Button
          >
        </div>
      {:else if group.conditions}
        <p class="break-all">{group.detail}</p>
        {#if total}
          {#await total then count}<p class="font-medium">{$t('pending_scope', { values: { count } })}</p>
          {:catch}<p>{$t('pending_count_error')}</p>{/await}
        {/if}
        <p>{$t('pending_rule_hint')}</p>
        <Button onclick={create} disabled={busy} size="small">{$t('saved_searches_new')}</Button>
      {/if}
      {#key item.id}
        <PendingRepair
          {item}
          targets={analysis.targets}
          recommended={group.preset}
          match={analysis.visual.get(item.id)}
          bind:busy
          onDone={() => {
            remove([item.id]);
            toastManager.primary($t('pending_applied'));
          }}
        />
      {/key}
    </div>
  </div>
  <div class="mt-3 grid grid-cols-4 gap-2 sm:grid-cols-6 lg:grid-cols-9 xl:grid-cols-12">
    {#each items.slice(start, start + size) as photo, i (photo.id)}
      <div class="relative">
        <button
          type="button"
          disabled={busy}
          class="block aspect-square w-full overflow-hidden rounded-lg aria-pressed:ring-2 aria-pressed:ring-immich-primary aria-pressed:ring-offset-2 dark:aria-pressed:ring-immich-dark-primary"
          aria-pressed={item.id === photo.id}
          onclick={() => (index = start + i)}
        >
          <img
            loading="lazy"
            class="size-full object-cover"
            src={getAssetMediaUrl({ id: photo.id, size: AssetMediaSize.Thumbnail })}
            alt={photo.originalFileName}
          />
        </button>
        {#if group.albumId}
          <input
            class="absolute inset-s-1 top-1 size-5 cursor-pointer"
            type="checkbox"
            aria-label={photo.originalFileName}
            disabled={busy}
            checked={selected.has(photo.id)}
            onchange={() => (selected.has(photo.id) ? selected.delete(photo.id) : selected.add(photo.id))}
          />
        {/if}
      </div>
    {/each}
  </div>
  {#if items.length > size}
    <div class="mt-3 flex justify-center gap-3">
      <Button size="small" variant="ghost" disabled={busy || start === 0} onclick={() => (index = start - size)}
        >{$t('previous')}</Button
      >
      <Button
        size="small"
        variant="ghost"
        disabled={busy || start + size >= items.length}
        onclick={() => (index = start + size)}>{$t('next')}</Button
      >
    </div>
  {/if}
{/if}
