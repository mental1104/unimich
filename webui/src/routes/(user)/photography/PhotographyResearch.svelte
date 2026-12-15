<script lang="ts">
  import AssetViewer from '#lib/components/asset-viewer/AssetViewer.svelte';
  import FramingPair from '#lib/components/asset-viewer/FramingPair.svelte';
  import Portal from '#lib/elements/Portal.svelte';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { getScenePairQuery, type ScenePair } from '#lib/queries/framing.query.ts';
  import {
    bucketLabel,
    getResearchFieldsQuery,
    getResearchQuery,
    readResearchScene,
    type ResearchFilter,
    type ResearchQuery,
    type ResearchSample,
  } from '#lib/queries/photography.query.ts';
  import { Route } from '#lib/route.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize, getAssetInfo, type AssetResponseDto } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';
  import { onDestroy } from 'svelte';
  import { t, type Translations } from 'svelte-i18n';
  import { page } from '$app/state';

  const study = page.url.searchParams.get('study');
  const owner = $derived(authManager.user.id);
  const fields = createQuery(
    () => getResearchFieldsQuery(owner),
    () => queryClient,
  );
  const operations = ['distribution', 'sort', 'cross'] as const;
  const sorts = ['random', 'typical', 'asc', 'desc'] as const;
  const presets = {
    habits: [
      ['focal', 'subjectArea'],
      ['focal', 'shot'],
    ],
    composition: [
      ['focal', 'subjectArea'],
      ['focal', 'shot'],
      ['topic', 'subjectX'],
      ['rating', 'thirds'],
      ['year', 'subjectX'],
    ],
    light: [
      ['ev', 'subjectBrightness'],
      ['metering', 'subjectDelta'],
      ['iso', 'light'],
    ],
  } as const;
  const groups = ['habits', 'composition', 'light'] as const;
  let group = $state<(typeof groups)[number]>(study === 'year' ? 'composition' : study === 'iso' ? 'light' : 'habits');
  let x = $state(study === 'year' ? 'year' : study === 'iso' ? 'iso' : 'focal');
  let y = $state(study === 'year' ? 'subjectX' : study === 'iso' ? 'light' : '');
  let mode = $state(study === 'year' || study === 'iso' ? 'cross' : 'distribution');
  let filters = $state<ResearchFilter[]>([]);
  let selection = $state<ResearchFilter[]>([]);
  let sort = $state('random');
  let seed = $state(crypto.randomUUID());
  let offset = $state(0);
  let from = $state('');
  let to = $state('');
  const query = $derived<ResearchQuery>({
    x,
    y: mode === 'cross' ? y : '',
    from,
    to,
    filters,
    selection,
    sort,
    seed,
    offset,
    limit: 48,
  });
  const result = createQuery(
    () => ({ ...getResearchQuery(owner, query), enabled: !!fields.data }),
    () => queryClient,
  );
  const xf = $derived(fields.data?.find((f) => f.id === x));
  const yf = $derived(fields.data?.find((f) => f.id === y));
  const metricFields = $derived(
    fields.data?.filter((f) => f.group === group || f.group === 'context' || f.id === x) ?? [],
  );
  const cells = $derived(
    [...(result.data?.cells ?? [])].sort((a, b) => {
      const missing = (v: string) => (v === '__missing' ? 1 : 0);
      return (
        missing(a.x) - missing(b.x) ||
        (xf?.edges ? Number(a.x) - Number(b.x) : a.x.localeCompare(b.x)) ||
        (yf?.edges ? Number(a.y) - Number(b.y) : a.y.localeCompare(b.y))
      );
    }),
  );
  const maximum = $derived(Math.max(1, ...cells.map((cell) => cell.count)));
  const label = (id: string) => $t(('photography_research.fields.' + id) as Translations);
  const bucket = (id: string, value: string) =>
    bucketLabel(
      fields.data?.find((f) => f.id === id),
      value,
      $t('photography_research.missing'),
    );
  function reset() {
    offset = 0;
    selection = [];
  }
  function switchGroup(value: typeof group) {
    group = value;
    x = { habits: 'focal', composition: 'subjectArea', light: 'brightness' }[value];
    y = '';
    reset();
  }
  function addFilter(field: string, value: string) {
    filters = [...filters.filter((f) => f.field !== field), { field, bucket: value }];
    reset();
  }
  function selectCell(a: string, b: string) {
    selection = [{ field: x, bucket: a }, ...(query.y ? [{ field: y, bucket: b }] : [])];
    offset = 0;
  }
  let asset = $state.raw<AssetResponseDto>();
  let loadingPhoto = $state(false);
  let photoError = $state(false);
  let currentId = $state('');
  let request: AbortController | undefined;
  const photos = $derived(result.data?.photos ?? []);
  const index = $derived(photos.findIndex((p) => p.id === currentId));
  async function open(photo: ResearchSample) {
    request?.abort();
    const controller = (request = new AbortController());
    loadingPhoto = true;
    photoError = false;
    try {
      const value = await getAssetInfo({ id: photo.id }, { signal: controller.signal });
      if (!controller.signal.aborted && value.ownerId === owner && !value.isTrashed) {
        currentId = value.id;
        asset = value;
      }
    } catch {
      if (!controller.signal.aborted) photoError = true;
    } finally {
      if (!controller.signal.aborted) loadingPhoto = false;
    }
  }
  async function navigate(order: 'previous' | 'next') {
    const photo = photos[index + (order === 'next' ? 1 : -1)];
    if (!photo) return false;
    await open(photo);
    return !photoError;
  }
  function close() {
    request?.abort();
    asset = undefined;
    assetViewerManager.showAssetViewer(false);
  }
  let pair = $state.raw<ScenePair>();
  let sceneError = $state(false);
  let sceneBusy = $state(false);
  const comparison = createQuery(
    () => getScenePairQuery(owner, pair),
    () => queryClient,
  );
  async function compare(photo: ResearchSample) {
    sceneBusy = true;
    sceneError = false;
    const controller = (request = new AbortController());
    try {
      const page = await readResearchScene(photo.id, controller.signal);
      const a = page.items.find((p) => p.id === photo.id),
        b = page.items.find((p) => p.id !== photo.id);
      if (!controller.signal.aborted && a && b) pair = [a, b];
      else if (!controller.signal.aborted) sceneError = true;
    } catch {
      if (!controller.signal.aborted) sceneError = true;
    } finally {
      if (!controller.signal.aborted) sceneBusy = false;
    }
  }
  onDestroy(() => {
    request?.abort();
    if (asset) assetViewerManager.showAssetViewer(false);
  });
</script>

<div class="research mx-auto max-w-[1500px] px-2 pb-12 md:px-4">
  <h2 class="mt-4 mb-5 text-2xl font-semibold">{$t('photography_research.title')}</h2>
  <nav class="mb-5 flex flex-wrap gap-2" aria-label={$t('photography_research.directions')}>
    {#each groups as name (name)}<button
        type="button"
        class="rounded-full bg-subtle px-4 py-3 text-sm aria-pressed:bg-primary/15 aria-pressed:text-primary"
        aria-pressed={group === name}
        onclick={() => switchGroup(name)}>{$t(`photography_research.${name}`)}</button
      >{/each}
  </nav>
  <details class="mb-4">
    <summary class="cursor-pointer text-sm text-primary"
      >{$t('photography_research.filters')}{#if from || to || filters.length}
        · {from} – {to} ({filters.length}){/if}</summary
    >
    <div class="my-3 flex flex-wrap gap-3 rounded-xl bg-subtle p-4 text-sm">
      <label
        >{$t('photography_research.from')}{#if !from}<span class="mx-1 text-xs text-slate-600 dark:text-slate-300"
            >{$t('photography_research.unbounded')}</span
          >{/if}<input
          class="ms-2 rounded-sm border border-current/20 bg-transparent p-1"
          type="date"
          bind:value={from}
          onchange={reset}
        /></label
      >
      <label
        >{$t('photography_research.to')}{#if !to}<span class="mx-1 text-xs text-slate-600 dark:text-slate-300"
            >{$t('photography_research.unbounded')}</span
          >{/if}<input
          class="ms-2 rounded-sm border border-current/20 bg-transparent p-1"
          type="date"
          bind:value={to}
          onchange={reset}
        /></label
      >
      {#each ['camera', 'lens', 'year', 'rating', 'topic'] as name (name)}
        <label class="flex items-center gap-2"
          >{label(name)}<select
            class="max-w-52 rounded-sm border border-current/20 bg-immich-bg p-1 dark:bg-immich-dark-bg"
            aria-label={label(name)}
            value=""
            onchange={(event) => {
              if (event.currentTarget.value) addFilter(name, event.currentTarget.value);
            }}
          >
            <option value="">{$t('all')}</option>
            {#if name === 'topic' && Object.keys(result.data?.facets[name] ?? {}).every((v) => v === '__missing')}<option
                value="portrait">{$t('framing.portrait')}</option
              ><option value="snow">{$t('framing.snow')}</option>{/if}
            {#each Object.entries(result.data?.facets[name] ?? {})
              .filter(([value]) => value !== '__missing')
              .sort(([a], [b]) => a.localeCompare(b)) as [value, count] (value)}<option {value}
                >{value} · {count}</option
              >{/each}
          </select></label
        >
      {/each}
    </div>
  </details>
  <div class="mb-3 flex flex-wrap gap-2 text-sm">
    {#each filters as filter (filter.field)}<button
        type="button"
        class="rounded-full bg-primary/15 px-3 py-1 text-primary"
        onclick={() => {
          filters = filters.filter((f) => f !== filter);
          reset();
        }}>{label(filter.field)} · {bucket(filter.field, filter.bucket)} ×</button
      >{/each}
  </div>
  <div class="mb-4 flex flex-wrap items-center gap-3 text-sm">
    <div
      class="flex max-w-full flex-wrap rounded-full bg-subtle p-1"
      aria-label={$t('photography_research.operations')}
    >
      {#each operations as value (value)}<button
          type="button"
          class="rounded-full px-4 py-2 aria-pressed:bg-primary/15 aria-pressed:text-primary"
          aria-pressed={mode === value}
          onclick={() => {
            mode = value;
            if (value === 'cross' && !y)
              y = group === 'habits' ? 'subjectArea' : group === 'composition' ? 'focal' : 'subjectDelta';
            reset();
          }}>{$t(`photography_research.${value}`)}</button
        >{/each}
    </div>
    <label
      >{label(x)}<select
        data-testid="research-x"
        class="ms-2 rounded-sm bg-subtle p-2"
        aria-label={$t('photography_research.metric')}
        bind:value={x}
        onchange={reset}
        >{#each metricFields as field (field.id)}<option value={field.id}
            >{label(field.id)}{field.unavailable ? ' · ' + $t('photography_research.missing') : ''}</option
          >{/each}</select
      ></label
    >
    {#if mode === 'cross'}<label
        >×<select
          data-testid="research-y"
          class="ms-2 max-w-64 rounded-sm bg-subtle p-2"
          aria-label={$t('photography_research.cross_metric')}
          bind:value={y}
          onchange={reset}
          >{#each fields.data ?? [] as field (field.id)}<option value={field.id}>{label(field.id)}</option
            >{/each}</select
        ></label
      >{/if}
    <select
      data-testid="research-sort"
      class="rounded-sm bg-subtle p-2"
      aria-label={$t('photography_research.sort')}
      bind:value={sort}
      onchange={() => (offset = 0)}
      >{#each sorts as value (value)}<option {value}>{$t(`photography_research.${value}`)}</option>{/each}</select
    >
    <button
      type="button"
      class="text-primary"
      onclick={() => {
        seed = crypto.randomUUID();
        offset = 0;
      }}>{$t('photography.refresh')}</button
    >
  </div>
  <div class="mb-4 flex flex-wrap gap-2 text-xs">
    {#each presets[group] as [a, b] (a + b)}<button
        type="button"
        class="rounded-full border border-current/15 px-3 py-2 text-primary"
        onclick={() => {
          x = a;
          y = b;
          mode = 'cross';
          reset();
        }}>{label(a)} × {label(b)}</button
      >{/each}
  </div>
  {#if group === 'composition'}<div class="mb-4 flex flex-wrap gap-3 text-sm text-primary">
      <a href={Route.explore('人像照片') + '&review=1'}>{$t('framing.portrait')} · {$t('composition_review.title')}</a
      ><a href={Route.explore('雪山') + '&review=1'}>{$t('framing.snow')} · {$t('composition_review.title')}</a><a
        href={Route.photography('subjects')}>{$t('photography.subjects')}</a
      >
    </div>{:else if group === 'light'}<a
      class="mb-4 inline-block text-sm text-primary"
      href={Route.photography('lighting')}>{$t('photography.lighting')}</a
    >{/if}
  <details class="mb-3 text-xs">
    <summary class="cursor-pointer">{$t('photography_research.method')}</summary>
    <p class="mt-2 max-w-5xl text-xs/relaxed text-slate-600 dark:text-slate-300">
      {$t(group === 'light' ? 'photography_research.jpeg' : 'photography_research.caution')}
    </p>
  </details>
  {#if fields.isError || result.isError}<div role="alert" class="rounded-xl bg-subtle p-5">
      {$t('loading_search_results_failed')}<button
        type="button"
        class="ms-4 text-primary"
        onclick={() => (fields.isError ? fields.refetch() : result.refetch())}>{$t('retry')}</button
      >
    </div>
  {:else if result.isPending}<p class="py-12" role="status">{$t('loading')}</p>
  {:else if result.data}
    <p data-testid="research-coverage" class="mb-4 text-sm text-slate-600 dark:text-slate-300">
      {$t('photography_research.coverage', {
        values: {
          total: result.data.total,
          valid: result.data.valid,
          percent: result.data.total ? Math.round((1000 * result.data.valid) / result.data.total) / 10 : 0,
          missingX: result.data.missingX,
          missingY: result.data.missingY,
        },
      })}
    </p>
    <details class="mb-3 text-xs">
      <summary class="cursor-pointer">{label(x)} · {xf?.unit}</summary>
      <p>
        {label(x)} · {xf?.unit} · {$t('photography_research.bucket_version')}
        {xf?.version}{query.y ? ' × ' + label(y) + ' · ' + yf?.unit : ''}
      </p>
    </details>
    <div class={mode === 'sort' ? '' : 'grid gap-5 lg:grid-cols-[minmax(0,1fr)_minmax(0,2fr)]'}>
      {#if mode !== 'sort'}<div
          data-testid="research-distribution"
          class="mb-6 grid max-h-[360px] gap-1 overflow-y-auto rounded-2xl bg-subtle p-3 sm:grid-cols-2 lg:grid-cols-1"
        >
          {#each cells as cell (cell.x + ':' + cell.y)}<button
              type="button"
              data-testid="research-cell"
              aria-pressed={selection[0]?.bucket === cell.x && (!query.y || selection[1]?.bucket === cell.y)}
              class="relative isolate min-h-12 overflow-hidden rounded-lg px-3 py-2 text-start text-xs hover:outline hover:outline-primary aria-pressed:outline aria-pressed:outline-primary"
              onclick={() => selectCell(cell.x, cell.y)}
              ><span
                class="absolute inset-y-0 inset-s-0 -z-10 bg-primary/15"
                style:width={Math.max(1, (cell.count / maximum) * 100) + '%'}
              ></span><span>{bucket(x, cell.x)}{query.y ? ' × ' + bucket(y, cell.y) : ''}</span><strong
                class="ms-3 tabular-nums">{cell.count}</strong
              ></button
            >{/each}
        </div>{/if}
      <div class="min-w-0">
        <div class="mb-4 flex flex-wrap items-center gap-3 text-sm">
          <h3 class="font-semibold">{$t('photography_research.photos')} · {result.data.matched}</h3>
          {#each selection as item (item.field)}<span>{label(item.field)} · {bucket(item.field, item.bucket)}</span
            >{/each}
          {#if selection.length}<button type="button" class="text-primary" onclick={reset}
              >{$t('photography_research.clear_selection')}</button
            ><button
              type="button"
              class="text-primary"
              onclick={() => {
                filters = [...filters.filter((f) => selection.every((s) => s.field !== f.field)), ...selection];
                reset();
              }}>{$t('photography_research.keep_filter')}</button
            >{/if}
        </div>
        {#if loadingPhoto || sceneBusy}<p role="status">{$t('loading')}</p>{/if}
        {#if photoError || sceneError || comparison.isError}<p role="alert">
            {$t('photography_research.photo_error')}
          </p>{/if}
        <div data-testid="research-photos" class="grid grid-cols-2 gap-2 md:grid-cols-3 xl:grid-cols-4">
          {#each photos as photo (photo.id)}<article class="relative overflow-hidden rounded-lg bg-subtle">
              <button
                type="button"
                class="block aspect-4/3 w-full"
                onclick={() => open(photo)}
                aria-label={$t('photography_research.open_photo')}
                ><img
                  class="size-full object-contain"
                  alt=""
                  loading="lazy"
                  src={getAssetMediaUrl({ id: photo.id, cacheKey: photo.version, size: AssetMediaSize.Thumbnail })}
                /></button
              >
              <div class="flex flex-wrap items-center justify-between gap-1 p-2 text-xs">
                <span
                  >{photo.x === null
                    ? $t('photography_research.missing')
                    : typeof photo.x === 'number'
                      ? Number(photo.x.toFixed(3)) + ' ' + (xf?.unit ?? '')
                      : photo.x}</span
                ><button type="button" class="text-primary" onclick={() => compare(photo)}
                  >{$t('photography.scenes')}</button
                >
              </div>
            </article>{/each}
        </div>
        {#if photos.length === 0}<p class="py-12 text-center text-slate-600 dark:text-slate-300">
            {$t('nothing_here_yet')}
          </p>{/if}
        <div class="mt-5 flex justify-center gap-6 text-sm text-primary">
          {#if offset > 0}<button type="button" onclick={() => (offset = Math.max(0, offset - 48))}
              >{$t('previous')}</button
            >{/if}{#if result.data.nextOffset !== null}<button
              type="button"
              onclick={() => (offset = result.data?.nextOffset ?? 0)}>{$t('framing.more')}</button
            >{/if}
        </div>
      </div>
    </div>
  {/if}
</div>
{#if asset}<Portal target="body"
    ><AssetViewer
      cursor={{ current: asset }}
      canPrevious={index > 0}
      canNext={index >= 0 && index < photos.length - 1}
      onNavigate={navigate}
      onAssetChange={(value) => (asset = value)}
      onClose={close}
    /></Portal
  >{/if}
{#if pair && comparison.data}<FramingPair
    assets={comparison.data.map((item) => item.asset)}
    preference={{ a: pair[0], b: pair[1] }}
    onclose={() => (pair = undefined)}
    onreview={(id) => {
      const photo = photos.find((p) => p.id === id) ?? { id, version: '', x: null, y: null };
      pair = undefined;
      void open(photo);
    }}
  />{/if}

<style>
  .research {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  select {
    max-width: 100%;
    min-width: 0;
  }
  label {
    min-width: 0;
    max-width: 100%;
  }
</style>
