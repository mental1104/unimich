<script lang="ts">
  import FramingDialog from '#lib/components/asset-viewer/FramingDialog.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import type { Topic } from '#lib/queries/framing.query.ts';
  import { Route } from '#lib/route.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiArrowRight, mdiChevronLeft, mdiChevronRight } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import ReviewGallery from './ReviewGallery.svelte';
  import { featured } from './featured.ts';

  const snow = createQuery(
    () => featured(authManager.user.id, 'snow'),
    () => queryClient,
  );
  const portrait = createQuery(
    () => featured(authManager.user.id, 'portrait'),
    () => queryClient,
  );
  let requested = $state<Topic>();
  const topic = $derived(
    requested ?? (snow.data?.items.length === 0 && portrait.data?.items.length ? 'portrait' : 'snow'),
  );
  let index = $state(0);
  const current = $derived(topic === 'snow' ? snow : portrait);
  const items = $derived(current.data?.items ?? []);
  const photo = $derived(items[index] ?? items[0]);
  const url = $derived(
    photo && getAssetMediaUrl({ id: photo.id, cacheKey: photo.version, size: AssetMediaSize.Preview }),
  );
  let selected = $state('');
  let changed = false;
  function move(step: number) {
    index = (index + step + items.length) % items.length;
  }
</script>

<div class="mx-auto max-w-[1500px] px-2 pb-12 md:px-4">
  <section
    class="grid overflow-hidden rounded-xl bg-[#17191b] text-white lg:grid-cols-[minmax(0,2fr)_minmax(300px,1fr)]"
  >
    <div
      class="relative isolate grid h-[clamp(260px,44svh,500px)] place-items-center overflow-hidden bg-[#101112] lg:h-[clamp(400px,57vh,680px)]"
    >
      {#if photo}
        {#key photo.id}
          <button
            type="button"
            data-testid="featured-photo"
            class="absolute inset-0 size-full"
            aria-label={$t('composition_review.title')}
            onclick={() => (selected = photo.id)}
          >
            <img src={url} alt="" class="absolute inset-0 size-full scale-110 object-cover opacity-35 blur-2xl" />
            <img src={url} alt="" class="relative size-full object-contain" />
          </button>
        {/key}
      {:else if current.isPending}<span role="status">{$t('loading')}</span>
      {:else if current.isError}<button type="button" onclick={() => void current.refetch()}
          >{$t('loading_search_results_failed')} · {$t('retry')}</button
        >
      {:else}<span>{$t('nothing_here_yet')}</span>{/if}
      {#if items.length > 1}
        <div
          class="absolute inset-e-4 bottom-4 flex items-center gap-1 rounded-full bg-black/60 p-1 text-xs tabular-nums backdrop-blur-md"
        >
          <button
            type="button"
            class="rounded-full p-2 hover:bg-white/20"
            aria-label={$t('previous')}
            onclick={() => move(-1)}><Icon icon={mdiChevronLeft} size="20" /></button
          >
          <span>{index + 1} / {items.length}</span>
          <button
            type="button"
            class="rounded-full p-2 hover:bg-white/20"
            aria-label={$t('next')}
            onclick={() => move(1)}><Icon icon={mdiChevronRight} size="20" /></button
          >
        </div>
      {/if}
    </div>
    <div class="flex flex-col items-start justify-center gap-5 p-6 sm:p-9 xl:gap-8 xl:p-12">
      <div class="flex gap-5 text-sm">
        {#each ['snow', 'portrait'] as name (name)}
          <button
            type="button"
            class="border-b border-transparent pb-1 text-white/60 aria-pressed:border-white aria-pressed:text-white"
            aria-pressed={topic === name}
            onclick={() => {
              requested = name === 'snow' ? 'snow' : 'portrait';
              index = 0;
            }}>{$t(name === 'snow' ? 'framing.snow' : 'framing.portrait')}</button
          >
        {/each}
      </div>
      <h2 class="text-2xl/snug font-medium text-balance xl:text-4xl">
        {$t(topic === 'snow' ? 'photography_research.snow_prompt' : 'photography_research.portrait_prompt')}
      </h2>
      <div class="flex flex-wrap items-center gap-5">
        {#if photo}<button
            type="button"
            class="inline-flex items-center gap-3 rounded-full bg-white px-5 py-3 text-sm font-semibold text-neutral-950 hover:bg-white/85"
            onclick={() => (selected = photo.id)}
            >{$t('photography_research.try_crop')} <Icon icon={mdiArrowRight} size="18" /></button
          >{/if}
        <a
          class="text-sm text-white/80 hover:underline"
          href={Route.explore(topic === 'snow' ? '雪山' : '人像照片') + '&review=1'}
          >{$t('photography_research.series')}</a
        >
      </div>
    </div>
  </section>
  <div class="mt-9 mb-4 flex flex-wrap items-center justify-between gap-3">
    <h2 class="text-xl font-semibold md:text-2xl">{$t('photography_research.choose')}</h2>
    <a class="flex items-center gap-2 text-sm text-primary" href={Route.photography('scenes')}
      >{$t('photography.scenes')}<Icon icon={mdiArrowRight} size="17" /></a
    >
  </div>
  <ReviewGallery topic="scenes" preview />
  <h2 class="mt-6 mb-3 text-xl font-semibold md:text-2xl">{$t('photography_research.habits')}</h2>
  {#each ['focal', 'year', 'iso'] as field (field)}
    <a
      href={Route.photography('analysis') + '&study=' + field}
      class="flex items-center justify-between gap-3 border-t border-current/10 py-5 hover:text-primary"
      >{$t(
        field === 'focal'
          ? 'photography_research.focal_prompt'
          : field === 'year'
            ? 'photography_research.year_prompt'
            : 'photography_research.iso_prompt',
      )}<Icon icon={mdiArrowRight} size="18" /></a
    >
  {/each}
</div>
{#if selected}<FramingDialog
    id={selected}
    {topic}
    onchange={() => (changed = true)}
    onclose={() => {
      selected = '';
      if (changed) {
        changed = false;
        index = 0;
        void current.refetch();
      }
    }}
  />{/if}
