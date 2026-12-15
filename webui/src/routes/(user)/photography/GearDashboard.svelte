<script lang="ts">
  import { queryClient } from '#lib/queries/client.ts';
  import {
    bucketLabel,
    getResearchFieldsQuery,
    reportQuery,
    type Gear,
    type ResearchFilter,
  } from '#lib/queries/photography.query.ts';
  import { createQuery } from '@tanstack/svelte-query';
  import { tick } from 'svelte';
  import { t, type Translations } from 'svelte-i18n';
  import { page } from '$app/state';
  import PhotographyResearch from './PhotographyResearch.svelte';
  import { aggregate, percentage } from './gear.ts';

  let { gear, owner, edit, reload }: { gear: Gear; owner: string; edit: () => void; reload: () => void } = $props();
  let advanced = $state(['focal', 'year', 'iso'].includes(page.url.searchParams.get('study') ?? ''));
  let drill = $state<ResearchFilter>();
  const report = createQuery(
    () => ({ ...reportQuery(owner, gear.revision), enabled: !advanced }),
    () => queryClient,
  );
  const fields = createQuery(
    () => getResearchFieldsQuery(owner),
    () => queryClient,
  );
  const data = $derived(report.data && 'reports' in report.data ? report.data : undefined);
  let model = $state(''),
    year = $state('');
  const filters = $derived([
    ...(model ? [{ field: 'camera', bucket: model }] : []),
    ...(year ? [{ field: 'year', bucket: year }] : []),
  ]);
  const stats = $derived(aggregate(data, model, year));
  const sum = $derived(stats.sum);
  const tabs = {
    overview: ['camera', 'focal', 'lens', 'month'],
    equipment: ['lens', 'focal', 'aperture', 'shutter', 'iso'],
    visual: ['subjectArea', 'shot', 'subjectX', 'subjectY', 'thirds', 'light', 'subjectDelta', 'topic'],
    preference: ['focal', 'lens', 'shot', 'light', 'topic', 'camera'],
    trend: ['month'],
  } as const;
  let tab = $state<keyof typeof tabs>('overview');
  const label = (field: string) => $t(('photography_research.fields.' + field) as Translations);
  const changes = $derived.by(() => {
    if (tab !== 'trend' || year || !data) return [];
    const list = stats.years.map((y) => ({ y, stats: aggregate(data, model, y) }));
    return ['focal', 'subjectArea', 'light', 'shot'].flatMap((field) => {
      const samples = list
        .map(({ y, stats }) => {
          const rows = stats.groups(field).filter((row) => row.bucket !== '__missing');
          return { y, rows, n: rows.reduce((n, r) => n + r.total, 0) };
        })
        .filter((item) => item.n >= 20);
      if (samples.length < 2) return [];
      const a = samples.at(-1),
        b = samples[0];
      if (!a) return [];
      const keys = new Set([...a.rows, ...b.rows].map((r) => r.bucket));
      const largest = [...keys]
        .map((bucket) => {
          const first = a.rows.find((r) => r.bucket === bucket)?.total ?? 0;
          const last = b.rows.find((r) => r.bucket === bucket)?.total ?? 0;
          return { bucket, first, last, change: Math.abs(first / a.n - last / b.n) };
        })
        .sort((x, y) => y.change - x.change)[0];
      if (largest.change < 0.05) return [];
      return {
        field,
        text: $t('gear.evolution', {
          values: {
            field: label(field),
            bucket: name(field, largest.bucket),
            first: a.y,
            last: b.y,
            before: percentage(largest.first, a.n),
            after: percentage(largest.last, b.n),
            n: a.n,
            m: b.n,
          },
        }),
      };
    });
  });
  function name(field: string, bucket: string) {
    if (bucket !== '__missing' && ['shot', 'topic', 'light'].includes(field))
      return $t((field === 'light' ? 'photography.' + bucket : 'gear.' + field + '_' + bucket) as Translations);
    if (field === 'camera') return gear.cameras.find((c) => c.model === bucket)?.name || bucket;
    return bucketLabel(
      fields.data?.find((f) => f.id === field),
      bucket,
      $t('photography_research.missing'),
    );
  }
  let back = $state<HTMLButtonElement>();
  function open(row?: ResearchFilter) {
    drill = row;
    advanced = true;
    void tick().then(() => back?.scrollIntoView({ block: 'nearest' }));
  }
  let expanded = $state<string[]>([]);
  const panels = $derived(
    tabs[tab].map((field) => {
      const groups = stats.groups(field);
      const known = groups.filter((r) => r.bucket !== '__missing');
      const valid = known.reduce((n, r) => n + r.total, 0);
      const best = field === 'month' ? known.sort((a, b) => b.total - a.total)[0] : known[0];
      const preference = tab === 'preference';
      const ranks = known
        .filter((r) => r.total >= 20 && r.favorites >= 5 && sum.favorites >= 20)
        .sort((a, b) => b.lift - a.lift);
      const top = ranks[0];
      const insight = preference
        ? top && top.lift >= 1.1
          ? $t('gear.liftInsight', {
              values: {
                bucket: name(field, top.bucket),
                times: top.lift.toFixed(2),
                favorites: top.favorites,
                total: top.total,
              },
            })
          : $t('gear.noLift')
        : field === 'month'
          ? valid >= 20 && best && best.total > (known[1]?.total ?? 0)
            ? $t('gear.peak', {
                values: { bucket: best.bucket, count: best.total, share: percentage(best.total, valid) },
              })
            : $t('gear.monthHint')
          : valid >= 20 && best && best.total > (known[1]?.total ?? 0)
            ? $t('gear.leading', {
                values: {
                  bucket: name(field, best.bucket),
                  count: best.total,
                  valid,
                  share: percentage(best.total, valid),
                },
              })
            : $t('gear.small');
      const shown = preference
        ? groups.sort((a, b) =>
            ranks.includes(a) ? (ranks.includes(b) ? b.lift - a.lift : -1) : ranks.includes(b) ? 1 : 0,
          )
        : groups;
      return { field, valid, insight, groups: shown, max: Math.max(1, ...groups.map((r) => r.total)) };
    }),
  );
</script>

{#if advanced}
  <button
    type="button"
    bind:this={back}
    class="ml-4 text-sm text-primary"
    onclick={() => {
      advanced = false;
      void report.refetch();
    }}>← {$t('gear.back')}</button
  >
  <PhotographyResearch {filters} {drill} />
{:else}
  <section class="mx-auto max-w-[1280px] px-2 pb-12 md:px-4">
    <header class="mb-6 flex flex-wrap items-center justify-between gap-4">
      <h2 class="text-2xl font-semibold tracking-tight md:text-3xl">{$t('photography_research.analysis')}</h2>
      <div class="flex max-w-full flex-wrap items-center gap-2 text-sm">
        <select
          class="max-w-full truncate rounded-xl bg-subtle px-3 py-2"
          aria-label={label('camera')}
          bind:value={model}
          ><option value="">{$t('gear.all')}</option>{#each gear.cameras as camera (camera.model)}<option
              value={camera.model}>{camera.name || camera.model}</option
            >{/each}</select
        >
        <select class="rounded-xl bg-subtle px-3 py-2" aria-label={label('year')} bind:value={year}
          ><option value="">{$t('photography_research.allTime')}</option>{#each stats.years as y (y)}<option value={y}
              >{y}</option
            >{/each}</select
        >
        <button type="button" data-testid="manage" class="p-2 text-primary" onclick={edit}>{$t('gear.manage')}</button>
      </div>
    </header>
    {#if report.isError || fields.isError}
      <button
        type="button"
        class="py-8 text-primary"
        onclick={() => {
          void report.refetch();
          void fields.refetch();
        }}>{$t('retry')}</button
      >
    {:else if !data || !fields.data}
      <p role="status" class="py-16 text-center opacity-70">{$t('gear.pending')}</p>
    {:else if data.revision !== gear.revision}
      <button type="button" onclick={reload}>{$t('gear.conflict')} · {$t('retry')}</button>
    {:else if !sum.total}
      <p class="py-12 text-center">{$t('gear.noData')}</p>
    {:else}
      <div class="grid grid-cols-2 gap-5 rounded-3xl bg-subtle p-6 md:grid-cols-4">
        {#each [['total', sum.total.toLocaleString(), ''], ['days', stats.days, ''], ['favorites', percentage(sum.favorites, sum.total), sum.favorites + ' / ' + sum.total], ['high', percentage(sum.high, sum.rated), sum.high + ' / ' + sum.rated]] as metric (metric[0])}
          <div>
            <div class="text-sm opacity-70">{$t(('gear.' + metric[0]) as Translations)}</div>
            <strong class="mt-1 inline-block text-2xl tracking-tight tabular-nums md:text-3xl">{metric[1]}</strong>
            <span class="inline-block text-xs opacity-65">{metric[2]}</span>
          </div>
        {/each}
      </div>
      <div class="my-6 flex gap-5 overflow-x-auto text-sm whitespace-nowrap">
        {#each Object.keys(tabs) as key (key)}
          <button
            type="button"
            class="border-b-2 border-transparent pb-2 aria-pressed:border-primary aria-pressed:font-semibold aria-pressed:text-primary"
            aria-pressed={key === tab}
            onclick={() => {
              tab = key as keyof typeof tabs;
              expanded = [];
            }}>{$t(('gear.' + key) as Translations)}</button
          >
        {/each}
      </div>
      <p class="mb-4 text-sm/6 opacity-70">{$t(tab === 'preference' ? 'gear.formula' : 'gear.hint')}</p>
      {#each changes as change (change.field)}<p class="mb-3 border-l-2 border-primary pl-3 text-sm/6">
          {change.text}
        </p>{/each}
      <div class="grid items-start gap-5" class:double={tab !== 'trend'}>
        {#each panels as panel (panel.field)}
          {const field = $derived(panel.field)}
          <article class="min-w-0 rounded-2xl border border-current/10 p-4 md:p-5">
            <h3 class="text-lg font-semibold">{label(field)}</h3>
            <p class="my-3 text-sm/6 text-primary">{panel.valid ? panel.insight : $t('gear.noMetric')}</p>
            {#if panel.valid}
              <div class="row mb-2 text-xs opacity-65">
                <span>{$t('gear.group')}</span><span>{$t('gear.total')}</span><span>{$t('gear.favorites')}</span><span
                  >{$t(tab === 'preference' ? 'gear.lift' : 'gear.high')}</span
                >
              </div>
              {#each panel.groups.slice(0, expanded.includes(field) ? undefined : tab === 'trend' ? 24 : 6) as row (row.bucket)}
                <button
                  type="button"
                  class="row w-full rounded-lg py-2 text-sm tabular-nums hover:bg-subtle"
                  data-testid="report-group"
                  onclick={() => open({ field, bucket: row.bucket })}
                >
                  <span class="min-w-0"
                    ><span class="block truncate" title={name(field, row.bucket)}>{name(field, row.bucket)}</span><span
                      class="mt-1 block h-1.5 rounded-sm bg-subtle"
                      ><span
                        class="block h-full rounded-sm bg-primary"
                        style:width={(100 * row.total) / panel.max + '%'}
                      ></span></span
                    ></span
                  >
                  <span>{row.total.toLocaleString()}</span><span>{percentage(row.favorites, row.total)}</span><span
                    >{tab === 'preference'
                      ? row.total >= 20 && sum.favorites >= 20
                        ? row.lift.toFixed(2) + '×'
                        : '—'
                      : percentage(row.high, row.rated)}</span
                  >
                </button>
              {/each}
              {#if panel.groups.length > (tab === 'trend' ? 24 : 6)}
                <button
                  type="button"
                  class="mt-3 text-sm text-primary"
                  onclick={() => {
                    expanded = expanded.includes(field) ? expanded.filter((x) => x !== field) : [...expanded, field];
                  }}>{$t(expanded.includes(field) ? 'gear.less' : 'gear.more')} · {panel.groups.length}</button
                >
              {/if}
            {/if}
          </article>
        {/each}
      </div>
    {/if}
    <button type="button" class="mt-6 py-2 text-sm text-primary" data-testid="advanced" onclick={() => open()}
      >{$t('gear.advanced')} →</button
    >
  </section>
{/if}

<style>
  .row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 4.5em 4.5em 4.5em;
    align-items: center;
    gap: 0.2rem;
    text-align: right;
  }
  .row > span:first-child {
    text-align: left;
  }
  @media (min-width: 1024px) {
    .double {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }
</style>
