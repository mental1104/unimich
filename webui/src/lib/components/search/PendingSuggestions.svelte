<script lang="ts">
  import PendingReview from '#lib/components/search/PendingReview.svelte';
  import { createPreloadedQuery } from '#lib/queries/client.ts';
  import { getUserConfigQuery } from '#lib/queries/config-user.query.ts';
  import { loadPendingGroups, type GroupLoader, type PendingAnalysis } from '#lib/queries/pending.query.ts';
  import { lang } from '#lib/stores/preferences.store.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import type { GroupKind, PendingGroup } from '#lib/utils/pending-groups.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { Button, Icon, LoadingSpinner } from '@immich/ui';
  import {
    mdiCalendarMonthOutline,
    mdiCameraOutline,
    mdiControllerClassicOutline,
    mdiFolderMoveOutline,
    mdiImageMultipleOutline,
    mdiRefresh,
  } from '@mdi/js';
  import { onMount, tick } from 'svelte';
  import { t } from 'svelte-i18n';
  import { SvelteSet } from 'svelte/reactivity';

  let { ratings, busy = $bindable() }: { ratings?: (number | null)[]; busy: boolean } = $props();
  const config = createPreloadedQuery(getUserConfigQuery);
  const kinds = [
    ['directory', 'pending_directory', mdiFolderMoveOutline],
    ['prefix', 'pending_prefix', mdiControllerClassicOutline],
    ['album', 'pending_album', mdiImageMultipleOutline],
    ['event', 'pending_event', mdiCalendarMonthOutline],
    ['source', 'pending_source', mdiCameraOutline],
  ] as const;
  const tabs = [[undefined, 'all'], ...kinds] as const;
  let filter = $state<GroupKind>();
  let limit = $state(12);
  let keyword = $state('');
  let scanned = $state(0);
  let loading = $state(true);
  let failure = $state(false);
  let active = $state.raw<PendingGroup>();
  let analysis = $state.raw<PendingAnalysis>();
  let load: GroupLoader | undefined;
  let controller: AbortController;
  const hidden = new SvelteSet<string>();
  const done = new SvelteSet<string>();
  const sections = $derived.by(() => {
    const needle = keyword.trim().toLowerCase();
    const visible =
      analysis?.groups.filter(
        (g) =>
          !hidden.has(g.key) &&
          (!needle || (g.title + ' ' + g.detail).toLowerCase().includes(needle)) &&
          g.items.some((p) => !done.has(p.id)),
      ) ?? [];
    return kinds
      .map(([kind, label, icon]) => ({ kind, label, icon, groups: visible.filter((g) => g.kind === kind) }))
      .filter((s) => s.groups.length);
  });
  let root: HTMLElement;
  async function top() {
    await tick();
    root?.scrollIntoView({ block: 'start' });
  }
  function open(group?: PendingGroup) {
    active = group;
    void top();
  }
  function category(kind?: GroupKind) {
    filter = kind;
    limit = 12;
  }
  async function scan(more = false) {
    loading = true;
    failure = false;
    active = undefined;
    scanned = 0;
    analysis = undefined;
    category();
    keyword = '';
    hidden.clear();
    done.clear();
    if (!more) {
      controller?.abort();
      controller = new AbortController();
      load = undefined;
    }
    const signal = controller.signal;
    try {
      load ??= await loadPendingGroups(
        signal,
        $lang,
        config.data.machineLearning.clip.enabled,
        ratings,
        (count) => (scanned = count),
      );
      const data = await load();
      if (!signal.aborted) analysis = data;
    } catch {
      if (!signal.aborted) failure = true;
    } finally {
      if (!signal.aborted) loading = false;
    }
  }
  onMount(() => {
    void scan();
    return () => controller.abort();
  });
</script>

<section class="mx-auto max-w-[100rem] px-2 py-3 sm:px-4" bind:this={root}>
  {#if loading}
    <div class="flex items-center justify-center gap-3 py-20 text-sm" role="status">
      <LoadingSpinner size="small" />{$t('pending_analyzing', { values: { count: scanned } })}
    </div>
  {:else if failure}
    <div role="alert" class="flex flex-col items-center gap-4 py-16">
      {$t('pending_failed')}<Button onclick={() => scan()}>{$t('retry')}</Button>
    </div>
  {:else if analysis && active}
    <PendingReview
      group={active}
      {analysis}
      {done}
      bind:busy
      back={() => open()}
      refresh={() => scan()}
      hide={() => {
        if (active) hidden.add(active.key);
        open();
      }}
    />
  {:else if analysis}
    <div class="flex flex-wrap items-center gap-2">
      <h2 class="text-lg font-semibold">{$t('pending_groups')}</h2>
      <span class="me-auto text-sm tabular-nums"
        >{$t('pending_batch', { values: { count: analysis.photos.length - done.size } })}</span
      >
      <input
        type="search"
        placeholder={$t('pending_find')}
        aria-label={$t('pending_find')}
        class="min-w-0 rounded-full border bg-transparent px-4 py-2 text-sm"
        bind:value={keyword}
      />
      <Button variant="ghost" size="small" leadingIcon={mdiRefresh} onclick={() => scan()}>{$t('refresh')}</Button>
      {#if analysis.hasNext}<Button variant="outline" size="small" onclick={() => scan(true)}
          >{$t('pending_older')}</Button
        >{/if}
    </div>
    <p class="mt-2 text-sm text-gray-600 dark:text-gray-300">{$t('pending_hint')}</p>
    {#if analysis.truncated}<p class="text-sm">{$t('pending_truncated')}</p>{/if}
    {#if analysis.unavailable}<p class="text-sm">{$t('pending_visual_error')}</p>{/if}
    <div class="my-5 flex flex-wrap items-center gap-2">
      {#each tabs as [kind, label] (label)}
        <button
          type="button"
          class="rounded-full bg-gray-100 px-4 py-2 text-sm aria-pressed:bg-immich-primary aria-pressed:text-white dark:bg-gray-800 dark:aria-pressed:bg-immich-dark-primary dark:aria-pressed:text-immich-dark-bg"
          aria-pressed={filter === kind}
          onclick={() => category(kind)}>{$t(label)}</button
        >
      {/each}
      {#if analysis.photos.length > done.size}
        <button
          class="ms-auto text-sm font-medium text-immich-primary hover:underline dark:text-immich-dark-primary"
          type="button"
          onclick={() => {
            if (analysis)
              open({ kind: 'source', key: 'all', title: $t('pending_manual'), detail: '', items: analysis.photos });
          }}>{$t('pending_manual')}</button
        >
      {/if}
    </div>
    {#if hidden.size}
      <button type="button" class="py-2 text-sm underline" onclick={() => hidden.clear()}
        >{$t('pending_restore', { values: { count: hidden.size } })}</button
      >
    {/if}
    {#each sections.filter((s) => !filter || s.kind === filter) as section (section.kind)}
      <div class="mb-8">
        <div class="mb-3 flex items-center gap-2">
          <Icon icon={section.icon} size="21" />
          <h3 class="font-semibold">{$t(section.label)}</h3>
          <span class="text-sm text-gray-600 dark:text-gray-300">{section.groups.length}</span>
          {#if !filter && section.groups.length > 6}<button
              type="button"
              class="ms-auto text-sm text-immich-primary hover:underline dark:text-immich-dark-primary"
              onclick={() => category(section.kind)}>{$t('all')}</button
            >{/if}
        </div>
        <div class="grid grid-cols-2 gap-x-3 gap-y-5 md:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5 2xl:grid-cols-6">
          {#each section.groups.slice(0, filter ? limit : 6) as group (group.key)}
            {const photos = $derived(group.items.filter((photo) => !done.has(photo.id)))}
            <button class="group min-w-0 self-start text-start" type="button" onclick={() => open(group)}>
              <div
                class="relative grid aspect-5/3 overflow-hidden rounded-xl bg-gray-100 dark:bg-gray-800"
                style:grid-template-columns={photos.length > 1 ? '2fr 1fr' : undefined}
              >
                {#each photos.slice(0, 3) as photo, i (photo.id)}
                  <img
                    loading="lazy"
                    alt=""
                    class="size-full min-h-0 object-cover transition-transform group-hover:scale-105"
                    class:row-span-2={i === 0 || photos.length === 2}
                    src={getAssetMediaUrl({ id: photo.id, size: AssetMediaSize.Thumbnail })}
                  />
                {/each}
                <span
                  class="absolute inset-e-2 bottom-2 rounded-full bg-black/65 px-2 py-0.5 text-xs text-white tabular-nums"
                  >{photos.length}</span
                >
              </div>
              <div
                class="mt-2 truncate text-sm font-medium group-hover:text-immich-primary dark:group-hover:text-immich-dark-primary"
                title={group.title}
              >
                {group.title}
              </div>
              <div class="truncate text-xs text-gray-600 dark:text-gray-300" title={group.detail}>
                {group.detail || $t(section.label)}
              </div>
            </button>
          {/each}
        </div>
        {#if filter && section.groups.length > limit}<div class="my-4 text-center">
            <Button variant="ghost" onclick={() => (limit += 24)}>{$t('load_more')}</Button>
          </div>{/if}
      </div>
    {:else}
      <p class="py-16 text-center text-gray-600 dark:text-gray-300">
        {analysis.photos.length > 0 ? $t('no_results') : $t('pending_albums_empty')}
      </p>
    {/each}
  {/if}
</section>
