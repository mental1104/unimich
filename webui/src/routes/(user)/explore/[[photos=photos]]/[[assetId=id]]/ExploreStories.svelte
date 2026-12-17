<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { Route } from '#lib/route.ts';
  import { lang } from '#lib/stores/preferences.store.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize, getBaseUrl } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiArrowLeft, mdiClose, mdiShuffle } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';

  type Photo = { id: string; day: string; revision: number };
  type Story = { kind: string; zh: string; en: string; photos: Photo[] };
  const chinese = $derived($lang.startsWith('zh'));
  let dialog: HTMLDialogElement;
  let path = $state<Photo[]>([]);
  const selected = $derived(path.at(-1));

  async function load(signal: AbortSignal, anchor?: string): Promise<Story[]> {
    const response = await fetch(getBaseUrl() + '/fork/search/explore', {
      method: 'POST',
      credentials: 'include',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ mode: 'stories', seed: crypto.getRandomValues(new Uint32Array(1))[0], anchor }),
      signal,
    });
    if ([400, 404, 405, 501].includes(response.status)) return [];
    if (!response.ok) throw new Error('Explore stories unavailable');
    const result = await response.json();
    return result.stories ?? [];
  }

  const home = createQuery(
    () => ({
      queryKey: ['explore-stories', authManager.user.id],
      queryFn: ({ signal }) => load(signal),
      gcTime: 0,
      retry: false,
      refetchOnWindowFocus: false,
    }),
    () => queryClient,
  );
  const walk = createQuery(
    () => ({
      queryKey: ['explore-walk', authManager.user.id, selected?.id],
      enabled: !!selected,
      queryFn: ({ signal, queryKey }) => load(signal, queryKey[2]),
      gcTime: 0,
      retry: false,
      refetchOnWindowFocus: false,
    }),
    () => queryClient,
  );
  function open(photo: Photo) {
    path.push(photo);
    if (!dialog.open) dialog.showModal();
  }
</script>

{#snippet strip(photos: Photo[])}
  <div class="flex snap-x gap-2.5 overflow-x-auto pb-1 sm:gap-3">
    {#each photos as photo (photo.id)}
      <button
        type="button"
        class="group relative aspect-4/3 max-w-80 min-w-36 flex-1 snap-start overflow-hidden rounded-xl bg-slate-700 sm:min-w-44 sm:rounded-2xl"
        onclick={() => open(photo)}
      >
        <img
          alt=""
          loading="lazy"
          class="absolute inset-0 size-full object-cover motion-safe:transition-transform motion-safe:duration-500 motion-safe:group-hover:scale-105"
          src={getAssetMediaUrl({ id: photo.id, cacheKey: String(photo.revision) })}
        />
        <time
          class="absolute bottom-2 left-2 rounded-full bg-black/55 px-2.5 py-1 text-xs font-semibold text-white tabular-nums backdrop-blur-sm"
          >{photo.day}</time
        >
      </button>
    {/each}
  </div>
{/snippet}

{#if home.data?.length || home.isError}
  <section data-testid="explore-stories" class="mt-7 sm:mt-9">
    <div class="flex items-center justify-between">
      <h2 class="text-xl font-semibold sm:text-2xl">{$t('explore_rediscover')}</h2>
      <button
        type="button"
        disabled={home.isFetching}
        class="flex items-center gap-1 rounded-full bg-primary/10 px-3 py-2 text-sm font-medium text-primary disabled:opacity-50"
        onclick={() => home.refetch()}
      >
        <Icon icon={mdiShuffle} size="18" />{home.isError ? $t('retry') : $t('explore_shuffle_topics')}
      </button>
    </div>
    {#if home.isError}<p role="alert">{$t('explore_topics_error')}</p>{/if}
    {#each home.data ?? [] as story (story.kind)}
      <h3 class="mt-5 mb-2 text-base font-semibold sm:text-lg">{chinese ? story.zh : story.en}</h3>
      {#key story.photos[0]?.id}{@render strip(story.photos)}{/key}
    {/each}
  </section>
{/if}

<dialog
  bind:this={dialog}
  onclose={() => (path = [])}
  aria-label={$t('explore_walk')}
  class="m-auto w-[min(96vw,1040px)] rounded-2xl bg-slate-950 p-3 text-white backdrop:bg-black/70 sm:p-5"
>
  {#if selected}
    <div class="mb-3 flex items-center gap-3">
      {#if path.length > 1}<button
          type="button"
          aria-label={$t('back')}
          class="rounded-full bg-white/15 p-2"
          onclick={() => path.pop()}><Icon icon={mdiArrowLeft} size="22" /></button
        >{/if}
      <a class="mr-auto font-medium underline underline-offset-4" href={Route.themeSearch('all', selected.id)}
        >{selected.day}</a
      >
      <button type="button" aria-label={$t('close')} class="rounded-full bg-white/15 p-2" onclick={() => dialog.close()}
        ><Icon icon={mdiClose} size="22" /></button
      >
    </div>
    {#key selected.id}
      <img
        class="h-[min(54dvh,640px)] w-full object-contain"
        src={getAssetMediaUrl({ id: selected.id, cacheKey: String(selected.revision), size: AssetMediaSize.Preview })}
        alt={selected.day}
      />
      <h3 class="mt-4 mb-2 font-semibold">{$t('explore_walk')}</h3>
      {#if walk.isPending}
        <div class="h-24 rounded-xl bg-white/10 motion-safe:animate-pulse"></div>
      {:else if walk.isError}
        <button type="button" onclick={() => walk.refetch()}>{$t('retry')}</button>
      {:else if walk.data?.[0]}
        {@render strip(walk.data[0].photos.slice(1))}
      {:else}
        <p>{$t('explore_walk_empty')}</p>
      {/if}
    {/key}
  {/if}
</dialog>
