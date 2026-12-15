<script lang="ts">
  import type { ResearchField, ResearchFilter } from '#lib/queries/photography.query.ts';
  import { t, type Translations } from 'svelte-i18n';
  import DistributionChart from './DistributionChart.svelte';
  import ExampleStage from './ExampleStage.svelte';
  import ThirdChart from './ThirdChart.svelte';
  import { percentage } from './gear.ts';
  import { distribution, interval, modes, thirdLines, type Mode, type Stats } from './visual.ts';

  let {
    owner,
    selectLine,
    field,
    stats,
    definition,
    filters,
    mode = $bindable(),
    preference,
    label,
    format,
    open,
  }: {
    owner: string;
    selectLine: (key: string) => void;
    field: string;
    stats: Stats;
    definition?: ResearchField;
    filters: ResearchFilter[];
    mode: Mode;
    preference: boolean;
    label: string;
    format: (field: string, key: string) => string;
    open: (filter: ResearchFilter, favorites: boolean) => void;
  } = $props();

  let lock = $state(''),
    compare = $state(false);
  const chart = $derived(distribution(stats.groups(field), field, definition, mode));
  const preferred = $derived(
    preference && stats.sum.favorites >= 20
      ? chart.bars
          .filter((b) => b.row && b.row.total >= 20 && b.row.favorites >= 5)
          .sort((a, b) => (b.row?.lift ?? 0) - (a.row?.lift ?? 0))[0]
      : undefined,
  );
  const lineStudy = $derived(thirdLines.includes(field));
  const onLine = $derived(lineStudy ? chart.bars.slice(0, 4).sort((a, b) => b.value - a.value)[0] : undefined);
  const choice = $derived(
    chart.bars.find((b) => b.bucket === lock) ?? preferred ?? (onLine?.value ? onLine : chart.peak),
  );
  const row = $derived(choice?.value ? choice.row : undefined);
  const possible = $derived(!!row && row.favorites > 0 && row.favorites < row.total);
  const paired = $derived(compare && possible);
  const spatial = $derived(
    lineStudy || field === 'coverage' || field.startsWith('outline') || field.startsWith('margin'),
  );
  const missing = $derived(
    mode === 'favorites' ? stats.sum.favorites - chart.favorites : stats.sum.total - chart.total,
  );
  function name(key: string) {
    if (lineStudy) return $t(('photoStudy.third_' + key) as Translations);
    if (field === 'coverage')
      return $t('photoStudy.coverCell', { values: { x: Number(key[0]) + 1, y: Number(key[2]) + 1 } });
    if (field === 'outlineLine' || field === 'outlineCross') {
      if (key === '0') return $t(field === 'outlineLine' ? 'photoStudy.touches' : 'photoStudy.covers');
      if (key === '1') return $t('photoStudy.near');
    } else if (field === 'position') {
      const [x, y] = key.split(':').map(Number);
      return 'X ' + x * 10 + '–' + (x + 1) * 10 + '% · Y ' + y * 10 + '–' + (y + 1) * 10 + '%';
    }
    if (field === 'hour') return key + ':00';
    return definition?.edges ? interval(definition, key) : format(field, key);
  }
  function share(value: number) {
    return value > 0 && value < 0.001 ? '<0.1%' : percentage(value, 1);
  }
  const insight = $derived.by(() => {
    if (!row || lineStudy) return '';
    if (field === 'coverage') return $t('photoStudy.coverTip');
    if (preference && row.total >= 20 && stats.sum.favorites >= 20 && row.favorites >= 5)
      return $t('gear.liftInsight', {
        values: { bucket: name(choice.bucket), times: row.lift.toFixed(2), favorites: row.favorites, total: row.total },
      });
    if (preference) return $t('gear.noLift');
    if (chart.favorites >= 20 && chart.total > chart.favorites) {
      let all = chart.peak,
        liked = chart.peak;
      for (const bar of chart.bars) {
        if (bar.all > all.all) all = bar;
        if (bar.liked > liked.liked) liked = bar;
      }
      const shares = { all: share(choice.all), liked: share(choice.liked) };
      if (
        !lock &&
        chart.bars.filter((b) => b.all === all.all).length === 1 &&
        chart.bars.filter((b) => b.liked === liked.liked).length === 1
      ) {
        return all === liked
          ? $t('photoStudy.samePeak', { values: { bucket: name(all.bucket), ...shares } })
          : $t('photoStudy.peaks', { values: { all: name(all.bucket), liked: name(liked.bucket) } });
      }
      return $t('photoStudy.shares', { values: shares });
    }
    if (lock) return '';
    const n = mode === 'favorites' ? chart.favorites : chart.total;
    if (n < 20 || chart.bars.filter((b) => b.value === choice.value).length !== 1) return $t('gear.small');
    return $t(mode === 'favorites' ? 'photoStudy.likedPeak' : 'gear.leading', {
      values: {
        bucket: name(choice.bucket),
        count: mode === 'favorites' ? row.favorites : row.total,
        valid: n,
        share: percentage(choice.value, 1),
      },
    });
  });
  const step = $derived(chart.bars.indexOf(choice));
  const radius = $derived(5 + 22 * (1 - step / Math.max(1, chart.bars.length - 1)));
</script>

<div class="mb-2 flex flex-wrap items-center justify-between gap-2">
  <div class="flex max-w-full rounded-full bg-subtle p-1 text-xs">
    {#each modes as value (value)}
      <button
        type="button"
        class="rounded-full px-3 py-2 aria-pressed:bg-white aria-pressed:font-medium aria-pressed:text-primary aria-pressed:shadow-sm dark:aria-pressed:bg-neutral-800"
        aria-pressed={mode === value}
        onclick={() => {
          if (mode === value) return;
          lock = choice?.bucket ?? '';
          mode = value;
          compare = false;
        }}>{$t(`photoStudy.${value}`)}</button
      >
    {/each}
  </div>
  {#if chart.total}
    <button
      type="button"
      class="rounded-full border border-current/15 px-4 py-2 text-xs text-primary aria-pressed:bg-subtle"
      aria-pressed={compare}
      onclick={() => (compare = !compare)}>{$t('photoStudy.compare')}</button
    >
  {/if}
</div>
{#if chart.max && choice}
  <div class="grid items-start gap-6" class:split={!paired}>
    <div class="min-w-0">
      {#if lineStudy}
        <ThirdChart
          {stats}
          {mode}
          {chart}
          {field}
          {name}
          {selectLine}
          selected={choice.bucket}
          pick={(key) => (lock = key)}
        />
      {:else}
        <div class="flex min-h-16 items-center justify-between gap-3">
          <div class="min-w-0">
            <p class="text-sm opacity-70">
              {label} · {mode === 'favorites' ? chart.favorites : chart.total} / {mode === 'favorites'
                ? stats.sum.favorites
                : stats.sum.total}
            </p>
            <h3 class="mt-1 text-2xl font-semibold tracking-tight wrap-break-word">{name(choice.bucket)}</h3>
          </div>
          {#if field === 'aperture'}
            <svg viewBox="0 0 80 80" class="size-20 shrink-0" aria-hidden="true">
              <circle cx="40" cy="40" r="39" fill="#17242b" />
              {#each [0, 45, 90, 135, 180, 225, 270, 315] as angle (angle)}
                <path
                  d={'M40 ' +
                    (40 - radius) +
                    ' L' +
                    (40 + radius * 0.71) +
                    ' ' +
                    (40 - radius * 0.71) +
                    ' L76 26 L65 14 Z'}
                  transform={'rotate(' + angle + ' 40 40)'}
                  fill="#5b777c"
                  stroke="#17242b"
                />
              {/each}
              <circle cx="40" cy="40" r={radius} fill="#bdeee3" style="transition:r .25s" />
            </svg>
          {:else if field === 'focal' || field === 'shutter'}
            <svg viewBox="0 0 90 70" class="w-24 shrink-0 text-teal-600" aria-hidden="true">
              {#if field === 'focal'}
                <path
                  d={'M10 35 L80 ' + (4 + step * 2.6) + ' V' + (66 - step * 2.6) + 'Z'}
                  fill="currentColor"
                  fill-opacity=".16"
                  stroke="currentColor"
                />
                <path d="M9 22V48 M17 35H80" stroke="currentColor" stroke-dasharray="3 3" />
              {:else}
                {#each Array.from({ length: 33 }, (_, i) => i) as i (i)}<path
                    d="M45 3V10"
                    transform={'rotate(' + (i * 8 - 128) + ' 45 40)'}
                    stroke="currentColor"
                    opacity=".6"
                  />{/each}
                <path
                  d="M45 40V12"
                  transform={'rotate(' + ((256 * step) / Math.max(1, chart.bars.length - 1) - 128) + ' 45 40)'}
                  stroke="currentColor"
                  stroke-width="3"
                /><circle cx="45" cy="40" r="4" fill="currentColor" />
              {/if}
            </svg>
          {/if}
        </div>
        <DistributionChart
          {chart}
          {definition}
          {field}
          {mode}
          {name}
          selected={choice.bucket}
          pick={(key) => (lock = key)}
        />
      {/if}
      {#if row}<div class="mt-4 flex flex-wrap gap-x-5 gap-y-2 border-t border-current/10 pt-3 text-sm tabular-nums">
          {#if mode === 'favorites'}
            <div data-testid="liked-count">
              <span class="mr-1 text-xs opacity-65">{$t('photoStudy.likedCount')}</span><b>{row.favorites}</b>
            </div>
            <div><span class="mr-1 text-xs opacity-65">{$t('photoStudy.rangeTotal')}</span><b>{row.total}</b></div>
          {:else}
            {#each [['total', row.total], ['favorites', percentage(row.favorites, row.total)], ['high', percentage(row.high, row.rated)]] as metric (metric[0])}
              <div>
                <span class="mr-1 text-xs opacity-65">{$t(('gear.' + metric[0]) as Translations)}</span><b
                  >{metric[1]}</b
                >
              </div>
            {/each}{/if}
          <button
            type="button"
            data-testid="report-group"
            class="ml-auto text-primary"
            onclick={() => open({ field, bucket: row.bucket }, mode === 'favorites')}
            >{$t('photography_research.photos')} →</button
          >
        </div>
      {/if}{#if insight}<p class="mt-4 text-sm/6 text-primary">{insight}</p>{/if}
    </div>
    <div class="min-w-0">
      {#if row}{#key JSON.stringify([field, row.bucket, mode, filters, paired])}
          <ExampleStage
            {owner}
            {field}
            bucket={row.bucket}
            {filters}
            {mode}
            {paired}
            missingPair={compare && !possible}
          />
        {/key}{:else}
        <p role="status" class="grid h-[clamp(300px,43vh,510px)] place-items-center rounded-2xl bg-subtle text-sm">
          {mode === 'favorites' && choice.row?.total
            ? $t('photoStudy.emptyLikes', { values: { count: choice.row.total } })
            : $t('photoStudy.emptyBin')}
        </p>
      {/if}
    </div>
  </div>
{:else}
  <div class="grid h-64 place-items-center rounded-2xl bg-subtle text-sm">
    {$t(chart.total ? 'photoStudy.noLikes' : 'gear.noMetric')}
  </div>
{/if}
{#if spatial && missing > 0}<p class="mt-3 text-xs opacity-70">
    {$t('photoStudy.coverMissing', { values: { count: missing } })}
  </p>{/if}
<details class="mt-4 text-xs/6 opacity-70">
  <summary class="cursor-pointer">{$t('photography_research.method')}</summary>
  <p>
    {$t('gear.hint')}
    {#if lineStudy}{$t('photoStudy.thirdRule')}
    {/if}{$t(spatial ? 'photoStudy.coverRule' : 'photoStudy.method')}
  </p>
  {#if preference}<p>{$t('gear.formula')}</p>{/if}
  {#if field === 'focal'}<p>{$t('photography_research.focal_note')}</p>{/if}
</details>

<style>
  @media (min-width: 1000px) {
    .split {
      grid-template-columns: minmax(0, 5fr) minmax(0, 6fr);
    }
  }
</style>
