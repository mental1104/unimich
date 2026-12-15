<script lang="ts">
  import AssetViewer from '#lib/components/asset-viewer/AssetViewer.svelte';
  import Portal from '#lib/elements/Portal.svelte';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { exploreCovers, exploreTopics } from '#lib/queries/collection.query.ts';
  import { Route } from '#lib/route.ts';
  import { lang } from '#lib/stores/preferences.store.ts';
  import { themeGroups } from '#lib/utils/explore-themes.ts';
  import { getAssetInfo } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';
  import { onDestroy } from 'svelte';
  import { t } from 'svelte-i18n';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { percentage } from './gear.ts';

  const owner = $derived(authManager.user.id);
  const topics = createQuery(
    () => ({
      queryKey: ['explore-topics', owner],
      queryFn: ({ signal }) => exploreTopics(0, signal),
      retry: false,
      staleTime: 60_000,
    }),
    () => queryClient,
  );
  const semantic = $derived(
    Object.entries(topics.data?.themes ?? {})
      .map(([id, t]) => ({ id, name: id, label: $lang.startsWith('zh') ? t.zh : t.en, count: t.total }))
      .sort((a, b) => b.count - a.count || a.label.localeCompare(b.label)),
  );
  const summary = createQuery(
    () => ({
      queryKey: ['theme-counts', owner],
      queryFn: ({ signal }) => exploreCovers(0, signal),
      select: (data) => ({
        unavailable: data.themesUnavailable,
        rows: themeGroups.map(({ name, id }) => ({ id, name, label: name, count: data.themes[id]?.total ?? 0 })),
      }),
      staleTime: 60_000,
    }),
    () => queryClient,
  );
  const total = $derived(summary.data?.rows[0].count ?? 0);
  const name = $derived(page.url.searchParams.get('theme'));
  const selected = $derived(name === 'latest' ? 'all' : name === '山川与雪山' ? '山川' : name);
  const id = $derived(page.params.assetId);
  const detail = createQuery(
    () => ({
      queryKey: ['theme-focus', owner, id],
      enabled: !!id,
      retry: false,
      gcTime: 0,
      queryFn: async ({ signal }) => {
        if (!id) return null;
        const asset = await getAssetInfo({ id }, { signal });
        return asset.ownerId === owner && !asset.isTrashed ? asset : null;
      },
    }),
    () => queryClient,
  );
  function close() {
    assetViewerManager.showAssetViewer(false);
    void goto(Route.explore(selected ?? 'all'), { replaceState: true });
  }
  onDestroy(() => {
    if (id) assetViewerManager.showAssetViewer(false);
  });
</script>

<section class="mx-auto max-w-[1000px] px-4 pb-10">
  <h2 class="mb-3 text-2xl font-semibold">{$t('photoStudy.themes')}</h2>
  {#if summary.isError || summary.data?.unavailable}<p role="alert">
      {$t('explore_themes_unavailable')}
      <button class="text-primary" type="button" onclick={() => summary.refetch()}>{$t('retry')}</button>
    </p>{/if}
  {#if summary.isPending}<p role="status">{$t('loading')}</p>
  {/if}
  {#if total || semantic.length}
    {#if total}<p class="mb-4 text-sm opacity-70">{$t('photoStudy.themeShare')}</p>{/if}
    {#each [semantic, summary.data?.rows ?? []] as rows, i (i)}
      {#if rows.length}
        <section class="mb-8" data-testid={i ? 'theme-overview' : 'explore-topics'}>
          <h3 class="my-3 font-semibold">{i ? $t('explore') : $t('explore_photo_topics')}</h3>
          {#each rows as row (row.id)}
            {#if row.count}
              <div
                data-testid="theme-group"
                class="grid grid-cols-[1fr_auto] items-center gap-x-4 gap-y-2 rounded-xl px-4 py-3"
                class:bg-subtle={row.name === selected}
              >
                <span class="font-medium">{row.id === 'all' ? $t('explore_all_photos') : row.label}</span>
                <span class="text-sm tabular-nums">{row.count.toLocaleString()} · {percentage(row.count, total)}</span>
                <div class="h-2 rounded-full bg-primary/10">
                  <div
                    class="h-full rounded-full bg-primary"
                    style:width={percentage(row.count, Math.max(total, rows[0].count))}
                  ></div>
                </div>
                <a class="text-xs text-primary" target="_blank" rel="noopener" href={Route.themeSearch(row.name)}
                  >{$t('photoStudy.searchGroup')} ↗</a
                >
              </div>
            {/if}
          {/each}
        </section>{/if}{/each}
  {:else if !summary.isError && !summary.isPending && !topics.isPending && !topics.isError}<p>
      {$t('nothing_here_yet')}
    </p>{/if}
  {#if topics.isError}<p role="alert">
      {$t('explore_topics_error')}
      <button class="text-primary" type="button" onclick={() => topics.refetch()}>{$t('retry')}</button>
    </p>{/if}
</section>
{#if id && detail.data}<Portal target="body"
    ><AssetViewer
      cursor={{ current: detail.data }}
      canPrevious={false}
      canNext={false}
      onNavigate={() => Promise.resolve(false)}
      onClose={close}
    /></Portal
  >
{:else if id && (detail.isError || detail.isSuccess)}<button type="button" onclick={close}>{$t('close')}</button>{/if}
