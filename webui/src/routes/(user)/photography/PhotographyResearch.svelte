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
    type ResearchResult,
    type ResearchSample,
  } from '#lib/queries/photography.query.ts';
  import { Route } from '#lib/route.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize, getAssetInfo, type AssetResponseDto } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';
  import { onDestroy, onMount } from 'svelte';
  import { t, type Translations } from 'svelte-i18n';
  import { page } from '$app/state';
  import ArchiveChart from './ArchiveChart.svelte';
  import ArchiveScope from './ArchiveScope.svelte';
  import { allTime, categories, currentRange, sections, type Scope, type Section } from './archive.ts';
  import { thirdLines } from './visual.ts';

  let { filters = [], search }: { filters?: ResearchFilter[]; search?: ResearchQuery } = $props();
  const study = page.url.searchParams.get('study');
  const owner = $derived(authManager.user.id);
  const fields = createQuery(
    () => getResearchFieldsQuery(owner),
    () => queryClient,
  );
  const operations = ['distribution', 'cross'] as const;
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

  let section = $state<Section>(
    study === 'iso' || study === 'year' ? 'custom' : study === 'focal' ? 'habits' : 'archive',
  );
  let x = $state(search?.x ?? (study === 'year' ? 'year' : study === 'iso' ? 'iso' : 'focal'));
  let y = $state(search?.y ?? (study === 'year' ? 'subjectX' : study === 'iso' ? 'light' : ''));
  let mode = $state(y ? 'cross' : 'distribution');
  const group = $derived(
    x === 'year' ? 'composition' : x === 'iso' ? 'light' : fields.data?.find((f) => f.id === x)?.group,
  );
  const comparing = $derived(section === 'compare');
  let scope = $state<Scope>({ from: search?.from ?? '', to: search?.to ?? '', filters: search?.filters ?? filters });
  let second = $state<Scope>({ ...allTime(), filters: [...filters, { field: 'favorite', bucket: 'yes' }] });
  let side = $state<'A' | 'B'>('A');
  let selection = $state<ResearchFilter[]>(search?.selection ?? []);
  let sort = $state(search ? 'random' : 'typical');
  let seed = $state(crypto.randomUUID());
  let offset = $state(0);
  const query = $derived<ResearchQuery>({
    ...currentRange(scope),
    evidence: false,
    x,
    y: mode === 'cross' ? y : '',
    selection,
    sort,
    seed,
    offset,
    limit: search ? 48 : 1,
  });
  const options = (q: ResearchQuery) => ({
    ...getResearchQuery(owner, q),
    retry: (attempt: number, error: Error) => attempt < 2 && error.message.endsWith('503'),
    retryDelay: 450,
  });
  // 同一范围下只切换区间时保留图表，隐藏上一次的照片，避免误认选区。
  function keepChart(previous: ResearchResult | undefined, prior: readonly unknown[] | undefined, q: ResearchQuery) {
    const before = prior?.[3] as ResearchQuery | undefined;
    if (
      before &&
      before.x === q.x &&
      before.y === q.y &&
      before.from === q.from &&
      before.to === q.to &&
      JSON.stringify(before.filters) === JSON.stringify(q.filters)
    )
      return previous;
  }
  const result = createQuery(
    () => ({
      ...options(query),
      placeholderData: (previous, prior) => keepChart(previous, prior?.queryKey, query),
      enabled: !!fields.data,
    }),
    () => queryClient,
  );
  // 服务端只提供一个分析槽，先读 A，完成后再申请 B。
  const other = createQuery(
    () => ({
      ...options({ ...query, ...currentRange(second) }),
      enabled: comparing && result.isSuccess && !result.isFetching,
    }),
    () => queryClient,
  );
  const shown = $derived(comparing && side === 'B' ? other.data : result.isPlaceholderData ? undefined : result.data);
  const xf = $derived(fields.data?.find((f) => f.id === x));
  const yf = $derived(fields.data?.find((f) => f.id === query.y));
  const metricFields = $derived(fields.data ?? []);
  const label = (id: string) => $t(('photography_research.fields.' + id) as Translations);
  const bucket = (id: string, value: string) =>
    (id === 'light' || id === 'role') && value !== '__missing'
      ? $t(('photography.' + value) as Translations)
      : id === 'placement' && value !== '__missing'
        ? $t(('photoStudy.layout_' + value) as Translations)
        : thirdLines.includes(id) && value !== '__missing'
          ? $t(('photoStudy.third_' + value) as Translations)
          : id === 'coverage'
            ? $t('photoStudy.coverCell', { values: { x: Number(value[0]) + 1, y: Number(value[2]) + 1 } })
            : (id === 'outlineLine' || id === 'outlineCross') && value === '0'
              ? $t(id === 'outlineLine' ? 'photoStudy.touches' : 'photoStudy.covers')
              : (id === 'outlineLine' || id === 'outlineCross') && value === '1'
                ? $t('photoStudy.near')
                : id === 'favorite' && value !== '__missing'
                  ? $t(value === 'yes' ? 'photography_research.liked' : 'photography_research.unliked')
                  : bucketLabel(
                      fields.data?.find((f) => f.id === id),
                      value,
                      $t('photography_research.missing'),
                    );
  let facets = $state.raw<ResearchResult['facets']>({});
  $effect(() => {
    if (result.data && !scope.from && !scope.to && scope.filters.length === 0) facets = result.data.facets;
  });
  const years = $derived(categories(result.data?.facets.year).sort(([a], [b]) => Number(a) - Number(b)));
  const most = $derived(Math.max(1, ...years.map(([, n]) => n)));
  function reset() {
    offset = 0;

    selection = [];
  }
  function metric(a: string, b = '') {
    x = a;
    y = b;
    mode = b ? 'cross' : 'distribution';
    reset();
  }
  function change(value: Section) {
    section = value;
    side = 'A';
    if (value === 'visual') metric('subjectX', 'subjectY');
    else if (value === 'archive' || value === 'habits') metric('focal');
    else metric(x);
  }
  function selectCell(a: string, b: string) {
    if (selection[0]?.bucket === a && (selection[1]?.bucket ?? '') === b) {
      reset();
      return;
    }
    selection = [{ field: x, bucket: a }, ...(query.y && query.y !== x ? [{ field: y, bucket: b }] : [])];
    offset = 0;
  }
  function filter(field: string, value: string) {
    scope.filters = [...scope.filters.filter((f) => f.field !== field), { field, bucket: value }];
    reset();
  }
  function formatValue(value: ResearchSample['x']) {
    if (value === null) return $t('photography_research.missing');
    if (typeof value !== 'number') return bucket(x, value);
    if (x === 'shutter' && value > 0 && value < 1) return '1/' + Math.round(1 / value) + ' s';
    if (x === 'aperture') return 'f/' + Number(value.toFixed(2));
    if (x === 'iso') return 'ISO ' + value;
    return Number(value.toFixed(3)) + ' ' + (xf?.unit ?? '');
  }
  const visual = [
    ['subjectX', 'subjectY'],
    ['subjectArea', ''],
    ['shot', ''],
    ['brightness', ''],
    ['light', ''],
    ['subjectDelta', ''],
    ['visualX', 'visualY'],
  ];
  type Study = {
    name: string;
    scope: Scope;
    second: Scope;
    section: Section;
    x: string;
    y: string;
    mode: string;
    sort: string;
    selection: ResearchFilter[];
  };
  let saved = $state<Study[]>([]);
  let name = $state('');
  let storageFailed = $state(false);
  const storageKey = $derived('photography-archive-v1:' + owner);
  onMount(() => {
    try {
      const list = JSON.parse(localStorage.getItem(storageKey) ?? '[]');
      if (Array.isArray(list))
        saved = list.filter(
          (item) =>
            item?.name &&
            sections.includes(item.section) &&
            Array.isArray(item.scope?.filters) &&
            Array.isArray(item.second?.filters) &&
            Array.isArray(item.selection),
        );
    } catch {
      storageFailed = true;
    }
  });
  function persist(list: Study[]) {
    try {
      localStorage.setItem(storageKey, JSON.stringify(list));
      saved = list;
      storageFailed = false;
    } catch {
      storageFailed = true;
    }
  }
  function restore(item: Study) {
    const value = $state.snapshot(item);
    scope = { ...value.scope, ...currentRange(value.scope) };
    second = { ...value.second, ...currentRange(value.second) };
    section = value.section;
    x = value.x;
    y = value.y;
    mode = value.mode === 'cross' ? 'cross' : 'distribution';
    sort = 'typical';
    selection = value.selection;
    side = 'A';
    offset = 0;

    seed = crypto.randomUUID();
  }
  const habits = ['camera', 'lens', 'focal', 'aperture', 'shutter', 'iso', 'ev', 'year'];
  let asset = $state.raw<AssetResponseDto>();
  let loadingPhoto = $state(false);
  let photoError = $state(false);
  let currentId = $state('');
  let request: AbortController | undefined;
  const photos = $derived(search ? (shown?.photos ?? []) : (shown?.photos.slice(0, 1) ?? []));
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

{#snippet controls()}
  <div class="my-5 flex flex-wrap items-center justify-between gap-4">
    <h2 class="text-2xl font-semibold tracking-tight md:text-3xl">{$t('photography_research.title')}</h2>
    <nav
      class="flex max-w-full gap-1 overflow-x-auto rounded-xl bg-subtle p-1 text-sm whitespace-nowrap"
      aria-label={$t('photography_research.directions')}
    >
      {#each sections as value (value)}
        <button
          type="button"
          class="shrink-0 rounded-lg px-3 py-2 hover:text-primary aria-pressed:bg-white aria-pressed:font-semibold aria-pressed:text-primary aria-pressed:shadow-sm dark:aria-pressed:bg-neutral-800"
          data-testid={'archive-' + value}
          aria-pressed={section === value}
          onclick={() => change(value)}>{$t(`photography_research.${value}`)}</button
        >
      {/each}
    </nav>
  </div>
  <details class="mb-4 text-sm">
    <summary class="w-fit cursor-pointer text-primary">{$t('photography_research.saved')} · {saved.length}</summary>
    <form
      class="my-3 flex flex-wrap gap-3"
      onsubmit={(event) => {
        event.preventDefault();
        if (name.trim() && saved.every((item) => item.name !== name.trim())) {
          persist([
            ...saved,
            $state.snapshot({ name: name.trim(), scope, second, section, x, y, mode, sort, selection }),
          ]);
          name = '';
        }
      }}
    >
      <input
        aria-label={$t('photography_research.study_name')}
        placeholder={$t('photography_research.study_name')}
        maxlength="60"
        class="max-w-full rounded-md bg-subtle px-3 py-2"
        bind:value={name}
      />
      <button
        type="submit"
        class="text-primary disabled:opacity-40"
        disabled={!name.trim() || saved.some((item) => item.name === name.trim())}
        >{$t('photography_research.save_local')}</button
      >
    </form>
    {#if storageFailed}<span role="alert">{$t('photography_research.storage_error')}</span>{/if}
    {#each saved as item (item.name)}
      <div class="mb-2 flex items-center gap-4">
        <button type="button" class="text-primary" onclick={() => restore(item)}>{item.name}</button><button
          type="button"
          aria-label={$t('delete') + ' ' + item.name}
          onclick={() => persist(saved.filter((v) => v.name !== item.name))}>×</button
        >
      </div>
    {/each}
  </details>
  {#key section + seed}
    <div class="mb-5 grid items-start gap-3 {comparing ? 'lg:grid-cols-2' : ''}">
      <ArchiveScope
        {scope}
        {bucket}
        {facets}
        side={comparing ? 'A' : ''}
        apply={(v) => {
          scope = v;
          reset();
        }}
      />
      {#if comparing}<ArchiveScope
          scope={second}
          {bucket}
          {facets}
          side="B"
          apply={(v) => {
            second = v;
            reset();
          }}
        />{/if}
    </div>
  {/key}
  {#if section === 'habits' || comparing}
    <div class="mb-5 flex flex-wrap gap-2 text-sm">
      {#each habits as id (id)}<button
          type="button"
          class="rounded-md px-3 py-2 hover:bg-subtle aria-pressed:bg-immich-primary/10 aria-pressed:text-primary"
          aria-pressed={x === id}
          onclick={() => metric(id)}>{label(id)}</button
        >{/each}
      <select
        data-testid="compare-metric"
        aria-label={$t('photography_research.metric')}
        value={x}
        onchange={(e) => metric(e.currentTarget.value)}
        class="rounded-md bg-subtle p-2"
      >
        {#each metricFields as f (f.id)}<option value={f.id}
            >{label(f.id)}{f.unavailable ? ' · ' + $t('photography_research.missing') : ''}</option
          >{/each}
      </select>
    </div>
  {:else if section === 'visual'}
    <div class="mb-5 flex flex-wrap gap-2 text-sm">
      {#each visual as [a, b] (a)}<button
          type="button"
          class="rounded-md px-3 py-2 hover:bg-subtle aria-pressed:bg-immich-primary/10 aria-pressed:text-primary"
          aria-pressed={x === a}
          onclick={() => metric(a, b)}>{b ? label(a) + ' × ' + label(b) : label(a)}</button
        >{/each}
    </div>
  {:else if section === 'custom'}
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
    </div>
    <div class="mb-4 flex flex-wrap gap-2 text-xs">
      {#each presets[group === 'light' || group === 'composition' ? group : 'habits'] as [a, b] (a + b)}<button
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
  {/if}
{/snippet}

<div class="research mx-auto max-w-[1500px] px-2 pb-12 md:px-4">
  {#if search}
    <div class="my-5 flex flex-wrap items-center gap-3">
      <div class="min-w-0 grow">
        <ArchiveScope
          {scope}
          {bucket}
          {facets}
          apply={(v) => {
            scope = v;
            offset = 0;
          }}
        />
      </div>
      <select
        data-testid="research-sort"
        class="rounded-sm bg-subtle p-2"
        aria-label={$t('photography_research.sort')}
        bind:value={sort}
        onchange={() => (offset = 0)}
        >{#each sorts as value (value)}<option {value}>{$t(`photography_research.${value}`)}</option>{/each}</select
      >
    </div>
  {:else}{@render controls()}{/if}
  {#if fields.isError || result.isError || (comparing && other.isError)}
    <div role="alert" class="my-5 text-sm">
      {$t('loading_search_results_failed')}
      <button
        type="button"
        class="text-primary"
        onclick={() => (fields.isError ? fields.refetch() : result.isError ? result.refetch() : other.refetch())}
        >{$t('retry')}</button
      >
    </div>
  {/if}
  {#if result.isPending && !fields.isError}
    <div class="grid h-64 place-items-center rounded-xl bg-subtle motion-safe:animate-pulse" role="status">
      {$t('loading')}
    </div>
  {:else if result.data}
    {#if !search && section === 'archive'}
      <section class="mb-7 grid gap-6 border-b border-current/10 pb-6 xl:grid-cols-2">
        <div class="grid grid-cols-2 gap-x-5 gap-y-4 sm:grid-cols-4">
          {#each [['works', result.data.total], ['bodies', categories(result.data.facets.camera).length], ['lenses', categories(result.data.facets.lens).length], ['years', years.length]] as [key, n] (key)}
            <div class="flex flex-col justify-center gap-2">
              <strong class="text-3xl tracking-tight tabular-nums md:text-4xl">{n.toLocaleString()}</strong><span
                class="text-sm opacity-70">{$t(('photography_research.' + key) as Translations)}</span
              >
            </div>
          {/each}
        </div>
        {#if years.length}
          <div class="flex gap-1 overflow-x-auto" data-testid="archive-years">
            {#each years as [year, count] (year)}
              <button
                type="button"
                class="group flex min-w-10 flex-1 flex-col items-center gap-1 text-xs tabular-nums"
                title={year + ' · ' + count.toLocaleString()}
                onclick={() => filter('year', year)}
              >
                <span class="flex h-20 w-full items-end justify-center"
                  ><span
                    class="w-2/3 max-w-10 rounded-t-sm bg-immich-primary/40 group-hover:bg-immich-primary dark:bg-immich-dark-primary/60"
                    style:height={Math.max(3, (count / most) * 100) + '%'}
                  ></span></span
                >
                {year}</button
              >
            {/each}
          </div>
        {/if}
      </section>
    {/if}
    {#if comparing}
      <div class="mb-5 grid grid-cols-2 gap-4 text-xl tabular-nums">
        <strong class="text-primary">A · {result.data.total.toLocaleString()}</strong><strong
          class="text-orange-700 dark:text-orange-300">B · {other.data?.total.toLocaleString() ?? '…'}</strong
        >
      </div>
      {#if other.isPending}<div role="status" class="mb-4 text-sm">B · {$t('loading')}</div>{/if}
    {/if}
    <div class={search ? '' : 'grid items-start gap-7 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]'}>
      {#if !search && xf}
        <div class="min-w-0">
          <h3 class="mb-2 text-lg font-semibold">
            {section === 'archive' ? $t('photography_research.focal_prompt') : label(x)}
          </h3>
          {#if x === 'focal'}<p class="mb-3 text-xs opacity-70">{$t('photography_research.focal_note')}</p>{/if}
          <ArchiveChart
            data={result.data}
            other={comparing ? other.data : undefined}
            {xf}
            {yf}
            {selection}
            select={selectCell}
          />
        </div>
      {/if}
      <div class="min-w-0">
        {#if comparing}<div class="mb-3 flex gap-4">
            {#each ['A', 'B'] as key (key)}<button
                type="button"
                data-testid={'samples-' + key}
                aria-pressed={side === key}
                class="rounded-md px-4 py-2 text-sm aria-pressed:bg-subtle aria-pressed:text-primary"
                onclick={() => (side = key === 'A' ? 'A' : 'B')}>{key} · {$t('photography_research.photos')}</button
              >{/each}
          </div>{/if}
        {#if result.isPlaceholderData && side === 'A'}<p role="status" class="py-12 text-center">
            {$t('loading')}
          </p>{/if}
        {#if shown}
          <div class="mb-4 flex flex-wrap items-center gap-3 text-sm">
            <h3 class="font-semibold">{$t('photography_research.photos')} · {shown.matched}</h3>
            {#each selection as item (item.field + item.bucket)}<span
                >{label(item.field)} · {bucket(item.field, item.bucket)}</span
              >{/each}
            {#if selection.length > 0}<button type="button" class="text-primary" onclick={reset}
                >{$t('photography_research.clear_selection')}</button
              >{#if !comparing && !search}<button
                  type="button"
                  class="text-primary"
                  onclick={() => {
                    scope.filters = [
                      ...scope.filters.filter((f) => selection.every((s) => s.field !== f.field)),
                      ...selection,
                    ];
                    reset();
                  }}>{$t('photography_research.keep_filter')}</button
                >{/if}{/if}
          </div>
          {#if loadingPhoto || sceneBusy}<p role="status">{$t('loading')}</p>{/if}
          {#if photoError || sceneError || comparison.isError}<p role="alert">
              {$t('photography_research.photo_error')}
            </p>{/if}
          {#if search}
            <div data-testid="research-photos" class="grid grid-cols-2 gap-2 md:grid-cols-3 xl:grid-cols-5">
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
                    <span>{formatValue(photo.x)}</span><button
                      type="button"
                      class="text-primary"
                      onclick={() => compare(photo)}>{$t('photography.scenes')}</button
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
                >{/if}{#if shown.nextOffset !== null}<button
                  type="button"
                  onclick={() => (offset = shown?.nextOffset ?? 0)}>{$t('framing.more')}</button
                >{/if}
            </div>
          {:else if shown.matched}
            <a
              class="text-sm text-primary"
              data-testid="archive-search"
              target="_blank"
              rel="noopener"
              href={Route.photoSearch({ ...query, ...currentRange(side === 'B' ? second : scope) })}
              >{$t('photoStudy.searchGroup')} ↗</a
            >
            {#if shown.photos[0]}
              <div class="mt-4" data-testid="archive-example">
                <button
                  class="block w-full"
                  type="button"
                  onclick={() => open(shown.photos[0])}
                  aria-label={$t('photography_research.open_photo')}
                >
                  <img
                    class="max-h-[48vh] w-full rounded-xl bg-subtle object-contain"
                    alt=""
                    src={getAssetMediaUrl({
                      id: shown.photos[0].id,
                      cacheKey: shown.photos[0].version,
                      size: AssetMediaSize.Preview,
                    })}
                  />
                </button>
                <p class="mt-2 text-sm">{$t('photoStudy.example')} · {label(x)} · {formatValue(shown.photos[0].x)}</p>
              </div>
            {/if}
          {:else}<p>{$t('nothing_here_yet')}</p>{/if}
        {/if}
      </div>
    </div>
    <details class="mt-8 border-t border-current/10 py-4 text-xs/relaxed">
      <summary class="cursor-pointer"
        >{$t('photography_research.method')} · {result.data.valid.toLocaleString()} / {result.data.total.toLocaleString()}
        · {result.data.total ? Math.round((1000 * result.data.valid) / result.data.total) / 10 : 0}%</summary
      >
      {#each comparing && other.data ? [result.data, other.data] : [result.data] as stats, i (i)}
        <p class="mt-3" data-testid="research-coverage">
          {comparing ? (i ? 'B · ' : 'A · ') : ''}{$t('photography_research.coverage', {
            values: {
              total: stats.total,
              valid: stats.valid,
              percent: stats.total ? Math.round((1000 * stats.valid) / stats.total) / 10 : 0,
              missingX: stats.missingX,
              missingY: stats.missingY,
            },
          })}
        </p>
      {/each}
      <p>
        {label(x)} · {$t('photography_research.bucket_version')}
        {xf?.version}{yf ? ' × ' + label(yf.id) + ' · ' + yf.version : ''}
      </p>
      <p class="mt-2">{$t('photography_research.caution')}</p>
      <p>{$t('photography_research.jpeg')}</p>
    </details>
  {/if}
</div>
{#if asset}<Portal target="body"
    ><AssetViewer
      cursor={{ current: asset }}
      initialPortrait={search?.x.startsWith('portrait')
        ? { bucket: search.filters.find((f) => f.field.startsWith('portrait'))?.bucket }
        : undefined}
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
