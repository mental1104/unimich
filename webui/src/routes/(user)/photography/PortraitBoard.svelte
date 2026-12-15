<script lang="ts">
  import { queryClient } from '#lib/queries/client.ts';
  import { getResearchQuery, type ResearchFilter } from '#lib/queries/photography.query.ts';
  import { Route } from '#lib/route.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { pointModes } from '#lib/utils/portrait-patterns.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';
  import { t, type Translations } from 'svelte-i18n';
  import ExampleStage from './ExampleStage.svelte';
  import PortraitZoom from './PortraitZoom.svelte';
  import { sampleQuery, type Stats } from './visual.ts';

  let {
    owner,
    stats,
    filters,
    refresh,
    searchLayout,
  }: {
    owner: string;
    stats: Stats;
    filters: ResearchFilter[];
    refresh: () => void;
    searchLayout: (key: string) => string;
  } = $props();
  const label = (key: string) => $t(('photoStudy.' + key) as Translations);
  let lens = $state(''),
    range = $state<ResearchFilter>();
  const scope = $derived([...filters, ...(lens ? [{ field: 'lens', bucket: lens }] : []), ...(range ? [range] : [])]);
  const summary = createQuery(
    () => ({
      ...getResearchQuery(owner, {
        ...sampleQuery('portraitLayout', '', scope, true),
        filters: scope,
        evidence: false,
        portraitSummary: true,
      }),
      retry: 2,
      retryDelay: 600,
    }),
    () => queryClient,
  );
  const facets = $derived(summary.data?.facets ?? {});
  const live = $derived(!!summary.data?.covers || !!lens || !!range);
  function rows(field: string) {
    return live
      ? Object.entries(facets[field] ?? {})
          .map(([bucket, total]) => ({ bucket, total }))
          .sort((a, b) => b.total - a.total)
      : stats.groups(field);
  }
  let zone = $state('');
  const zones = $derived(rows('portraitZone'));
  const extras = $derived(
    zone === 'gold'
      ? ['gold0', 'gold1', 'cross0', 'cross1', 'cross2', 'cross3']
      : Array.from({ length: zone === 'grid' ? 9 : 100 }, (_, i) => zone + i),
  );
  const groups = $derived(rows('portraitLayout').filter((r) => r.total));
  const lessons = $derived(rows('portraitLesson').filter((r) => r.total));
  let review = $state(false);
  let selected = $state('');
  let joint = $state(false);
  const studying = $derived(!zone && review && lessons.length > 0);
  const point = $derived(groups.every((r) => !r.bucket.startsWith('axis')));
  let mode = $state(0);
  const patterns = $derived(rows('portraitPattern').filter((r) => r.total));
  const pattern = $derived(
    !zone && point && mode > 0 && !studying && patterns.some((r) => pointModes[mode].keys.includes(r.bucket)),
  );
  const keys = $derived(
    zone
      ? extras
      : point
        ? pointModes[pattern ? mode : 0].keys
        : [
            'axisLeft',
            'axisCenter',
            'axisRight',
            'axisOther',
            ...['farLeft', 'farRight'].filter((k) => zones.some((r) => r.bucket === k)),
            ...groups.filter((r) => r.bucket.startsWith('point')).map((r) => r.bucket),
          ],
  );
  const positions = $derived(
    zone ? zones : pattern ? patterns : [...groups, ...zones.filter((r) => r.bucket.startsWith('far'))],
  );
  const count = (key: string) => positions.find((r) => r.bucket === key)?.total ?? 0;
  const options = $derived(studying ? lessons : positions.filter((r) => keys.includes(r.bucket)));
  const current = $derived(
    options.find((r) => r.bucket === selected) ??
      options.find((r) => !r.bucket.endsWith('Other')) ??
      options[0] ?? { bucket: '', total: 0 },
  );
  const aligned = $derived(
    !studying && rows('portraitJoint').find((r) => r.bucket === current.bucket + 'On' && r.total),
  );
  const field = $derived(
    zone || current.bucket.startsWith('far')
      ? 'portraitZone'
      : studying
        ? 'portraitLesson'
        : pattern
          ? 'portraitPattern'
          : joint && aligned
            ? 'portraitJoint'
            : 'portraitLayout',
  );
  const bucket = $derived(joint && aligned ? aligned.bucket : current.bucket);
  const query = $derived({
    ...sampleQuery(field, bucket, scope, true),
    x: field === 'portraitZone' ? 'portraitLayout' : field,
    limit: 10,
  });
  const peak = $derived(Math.max(1, ...options.map((r) => r.total)));
  const cells = $derived(zone === 'heat' ? 10 : 3);
  function name(key: string, i: number) {
    return zone === 'grid' || zone === 'heat'
      ? $t('photoStudy.coverCell', { values: { x: (i % cells) + 1, y: Math.floor(i / cells) + 1 } })
      : label('layout_' + key);
  }

  function choose(key: string) {
    selected = key;
    joint = false;
  }
</script>

<PortraitZoom {facets} bind:lens bind:range />
<div
  class="grid grid-cols-1 items-start gap-5 rounded-2xl bg-[#131518] p-3 text-zinc-100 lg:grid-cols-[minmax(0,1fr)_300px] lg:p-5"
>
  {#if summary.isPending}<p class="p-10">{$t('loading')}</p>
  {:else if summary.isError}<button type="button" class="p-10" onclick={() => summary.refetch()}>{$t('retry')}</button>
  {:else if bucket}
    {#key JSON.stringify(query)}<ExampleStage
        {owner}
        refresh={() => {
          refresh();
          void summary.refetch();
        }}
        {query}
        {field}
        {bucket}
      />{/key}
  {:else}<p class="p-10">{$t('nothing_here_yet')}</p>{/if}
  <div class="grid min-w-0 gap-3 lg:max-h-[min(710px,calc(53dvh+135px))] lg:overflow-y-auto lg:pr-1">
    <div class="flex gap-5 border-b border-subtle">
      {#each [false, true] as mode (mode)}
        {#if !mode || lessons.length}
          <button
            type="button"
            aria-pressed={!zone && studying === mode}
            class="min-h-11 border-b-2 border-transparent font-medium aria-pressed:border-indigo-200 aria-pressed:text-indigo-200"
            onclick={() => {
              zone = '';
              review = mode;
              choose('');
            }}>{label(mode ? 'reviewCases' : 'standings')}</button
          >
        {/if}
      {/each}
    </div>
    {#if studying}
      <div class="grid grid-cols-2 gap-2">
        {#each lessons as row (row.bucket)}
          <button
            type="button"
            aria-pressed={current === row}
            class="rounded-xl bg-white/10 p-3 text-start text-sm aria-pressed:bg-primary aria-pressed:text-white"
            onclick={() => choose(row.bucket)}
            >{label(row.bucket)} <span class="block text-lg tabular-nums">{row.total}</span></button
          >
        {/each}
      </div>
      <p class="border-s-2 border-amber-400 ps-3 text-sm/6">{label(current.bucket + 'Tip')}</p>
    {:else}
      {#if zones.length}
        <div class="flex flex-wrap gap-1 text-sm">
          {#each ['grid', 'gold', 'heat'] as id (id)}
            <button
              type="button"
              class="rounded-lg px-3 py-2 aria-pressed:bg-indigo-200 aria-pressed:text-zinc-900"
              aria-pressed={zone === id}
              data-testid={'zone-' + id}
              onclick={() => {
                zone = zone === id ? '' : id;
                choose('');
              }}>{label(id)}</button
            >
          {/each}
        </div>
      {/if}
      {#if point && !zone}
        <div class="flex gap-2">
          {#each pointModes as m, i (m.name)}
            {#if !i || patterns.some((r) => m.keys.includes(r.bucket))}
              <button
                type="button"
                data-testid={'mode-' + m.name}
                aria-pressed={mode === i}
                class="min-h-10 rounded-xl px-3 text-sm aria-pressed:bg-primary aria-pressed:text-white"
                onclick={() => {
                  mode = i;
                  choose('');
                }}>{label(m.name)}</button
              >
            {/if}
          {/each}
        </div>
      {/if}
      <div
        class={'grid ' +
          (zone === 'heat' ? 'grid-cols-10 gap-0.5' : zone === 'grid' ? 'grid-cols-3 gap-1' : 'grid-cols-2 gap-2')}
      >
        {#each keys as key, i (key)}
          <button
            type="button"
            hidden={pattern && !count(key)}
            disabled={!count(key)}
            data-testid={'layout-' + key}
            aria-pressed={current.bucket === key}
            title={name(key, i) + ' · ' + count(key)}
            aria-label={name(key, i) + ' · ' + count(key)}
            class={'overflow-hidden border border-white/10 text-sm disabled:opacity-40 aria-pressed:border-indigo-200 aria-pressed:bg-indigo-400/20 aria-pressed:text-indigo-200 ' +
              (zone === 'heat' ? 'aspect-square rounded-sm' : 'min-h-11 rounded-xl bg-white/5')}
            style:background-color={zone === 'heat' || zone === 'grid'
              ? 'rgba(130,140,255,' + (0.05 + 0.7 * Math.sqrt(count(key) / peak)) + ')'
              : undefined}
            onclick={() => choose(key)}
          >
            {#if zone !== 'heat'}
              {const cover = $derived(summary.data?.covers?.[key])}
              {#if cover && zone !== 'grid'}<div class="relative h-20 bg-black">
                  <img
                    class="size-full object-contain"
                    alt=""
                    loading="lazy"
                    src={getAssetMediaUrl({ id: cover.id, cacheKey: cover.version, size: AssetMediaSize.Thumbnail })}
                  />
                </div>{/if}
              <span class="flex flex-wrap items-center justify-between gap-1 p-2 text-xs"
                >{name(key, i)} <strong class="tabular-nums">{count(key)}</strong></span
              >
            {/if}
          </button>
        {/each}
      </div>
      {#if aligned}
        <button
          type="button"
          aria-pressed={joint}
          class="min-h-11 rounded-xl border border-subtle text-sm aria-pressed:bg-primary aria-pressed:text-white"
          onclick={() => (joint = !joint)}>{label('alsoHead')} · {aligned.total}</button
        >
      {/if}
      <p class="text-xs/5 opacity-75">
        {#if zone}{label(zone === 'gold' ? 'goldHint' : 'zoneHint')}
          {#if bucket}{name(bucket, keys.indexOf(bucket))} · {current.total}{/if}{:else}{label(
            pattern ? (mode === 1 ? 'lineRule' : 'precisionRule') : point ? 'pointRule' : 'axisRule',
          )}{#if keys.includes('farLeft') || keys.includes('farRight')}
            {label('edgeHint')}{/if}{/if}
      </p>
    {/if}
    {#if bucket}<div class="flex flex-wrap justify-between gap-2 text-sm text-indigo-200">
        <a href={Route.photoSearch(query)} target="_blank" rel="noopener">{$t('photography_research.photos')} →</a>
        {#if !studying && field !== 'portraitZone' && !range && !lens && filters.every((f) => f.field !== 'camera')}<a
            href={searchLayout(bucket)}
            data-testid="portrait-search">{label('searchAll')} ↗</a
          >{/if}
      </div>{/if}
  </div>
</div>
