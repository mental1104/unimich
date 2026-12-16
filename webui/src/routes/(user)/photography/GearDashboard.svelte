<script lang="ts">
  import { queryClient } from '#lib/queries/client.ts';
  import { bucketLabel, getResearchFieldsQuery, reportQuery, type Gear } from '#lib/queries/photography.query.ts';
  import { createQuery } from '@tanstack/svelte-query';
  import { tick } from 'svelte';
  import { t, type Translations } from 'svelte-i18n';
  import { snapshot } from '$app/navigation';
  import { page } from '$app/state';
  import PhotographyResearch from './PhotographyResearch.svelte';
  import StudyPanel from './StudyPanel.svelte';
  import ThirdChart from './ThirdChart.svelte';
  import { aggregate, percentage } from './gear.ts';
  import { interval, thirdLines, type Mode } from './visual.ts';

  let {
    portrait = false,
    gear,
    owner,
    edit,
    reload,
  }: { portrait?: boolean; gear: Gear; owner: string; edit: () => void; reload: () => void } = $props();
  let advanced = $state(['focal', 'year', 'iso'].includes(page.url.searchParams.get('study') ?? ''));
  const lighting = page.url.searchParams.get('theme') === 'lighting';
  const report = createQuery(
    () => ({ ...reportQuery(owner, gear.revision), enabled: !advanced, notifyOnChangeProps: 'all' as const }),
    () => queryClient,
  );
  const fields = createQuery(
    () => ({ ...getResearchFieldsQuery(owner), notifyOnChangeProps: 'all' as const }),
    () => queryClient,
  );
  const data = $derived(report.data && 'reports' in report.data ? report.data : undefined);
  let model = $state(''),
    year = $state('');
  let shot = $state('all'),
    focal = $state('all');
  if (portrait)
    snapshot({
      id: 'portrait-filters-' + owner,
      capture: () => ({ model, shot, focal }),
      restore: (value) => {
        ({ model, shot, focal } = value);
      },
    });
  const prefix = $derived('portrait/' + shot + '/' + focal + '/');
  const filters = $derived([
    ...(portrait ? [{ field: 'topic', bucket: 'portrait' }] : []),
    ...(portrait && shot !== 'all' ? [{ field: 'shot', bucket: shot }] : []),
    ...(portrait && focal !== 'all' ? [{ field: 'focal', bucket: focal }] : []),
    ...(model ? [{ field: 'camera', bucket: model }] : []),
    ...(year ? [{ field: 'year', bucket: year }] : []),
  ]);
  const stats = $derived(aggregate(data, model, year));
  const sum = $derived(stats.sum);
  const portraitSum = $derived.by(() => {
    const counts = { total: 0, favorites: 0, high: 0, rated: 0 };
    for (const row of stats.groups(prefix + 'camera')) {
      counts.total += row.total;
      counts.favorites += row.favorites;
      counts.high += row.high;
      counts.rated += row.rated;
    }
    return counts;
  });
  const scoped = $derived({
    ...stats,
    sum: portraitSum,
    groups: (key: string) => stats.groups(prefix + key),
  });
  const focalField = $derived(fields.data?.find((f) => f.id === 'focal'));
  const available = (scope: string) =>
    stats.groups('portrait/' + scope + '/portraitLayout').some((r) => r.total > 0) ||
    stats.groups('portrait/' + scope + '/coverage').some((r) => r.bucket === '__valid' && r.total > 0);
  const bands = $derived((focalField?.edges ?? []).map((_, i) => String(i)).filter((id) => available(shot + '/' + id)));

  const directions = ['marginLeft', 'marginRight', 'marginTop', 'marginBottom'];
  const tabs = {
    overview: ['focal', 'camera', 'lens', 'month'],
    equipment: ['focal', 'aperture', 'shutter', 'iso', 'ev', 'hour', 'lens'],
    visual: ['thirdLeft', 'coverage', 'marginLeft', 'subjectDelta', 'light', 'topic', 'outlineLine', 'outlineCross'],
    landmarks: ['position', 'thirdsLine', 'thirds', 'shot', 'spaceTop', 'bodyHeight', 'subjectArea'],
    preference: ['focal', 'lens', 'iso', 'aperture', 'shot', 'light', 'topic', 'camera'],
    trend: ['month', 'hour'],
  } as const;
  let field = $state(lighting ? 'light' : 'focal');
  let mode = $state<Mode>('all');
  const short = (key: string) =>
    [
      'position',
      'thirds',
      'thirdsLine',
      'subjectArea',
      'shot',
      'spaceTop',
      'bodyHeight',
      'subjectDelta',
      'light',
      'topic',
    ].includes(key)
      ? $t(('photoStudy.' + key) as Translations)
      : label(key);
  let tab = $state<keyof typeof tabs>(lighting ? 'visual' : 'overview');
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
  function open() {
    advanced = true;
    void tick().then(() => back?.scrollIntoView({ block: 'nearest' }));
  }
</script>

{#if advanced}
  <button
    type="button"
    bind:this={back}
    class="ml-4 text-sm text-primary"
    onclick={() => {
      advanced = false;
      void report.refetch();
    }}>← {$t(portrait ? 'photoStudy.portrait' : 'gear.back')}</button
  >
  <PhotographyResearch {filters} />
{/if}
{#if !advanced}
  <section hidden={advanced} data-study-dashboard class="mx-auto max-w-[1280px] px-2 pb-12 md:px-4">
    <header class="mb-3 flex flex-wrap items-center justify-between gap-4">
      <h2 class="text-2xl font-semibold tracking-tight md:text-3xl">
        {$t(portrait ? 'photoStudy.portrait' : 'photography_research.analysis')}
      </h2>
      <div class="flex max-w-full flex-wrap items-center gap-2 text-sm">
        <select
          class="max-w-full truncate rounded-xl bg-subtle px-3 py-2"
          aria-label={label('camera')}
          bind:value={model}
          onchange={() => {
            shot = 'all';
            focal = 'all';
          }}
          ><option value="">{$t('gear.all')}</option>{#each gear.cameras as camera (camera.model)}<option
              value={camera.model}>{camera.name || camera.model}</option
            >{/each}</select
        >
        {#if !portrait}<select class="rounded-xl bg-subtle px-3 py-2" aria-label={label('year')} bind:value={year}
            ><option value="">{$t('photography_research.allTime')}</option>{#each stats.years as y (y)}<option value={y}
                >{y}</option
              >{/each}</select
          >
        {/if}<button type="button" data-testid="manage" class="p-2 text-primary" onclick={edit}
          >{$t('gear.manage')}</button
        >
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
    {:else if portrait}
      <div class="mb-4 flex flex-wrap items-center gap-3" data-testid="portrait-study">
        <div class="flex flex-wrap rounded-xl bg-subtle p-1 text-sm">
          {#each ['all', 'waist', 'full', 'environment', 'staffage', 'group'] as id (id)}
            <button
              type="button"
              data-testid={'shot-' + id}
              class="rounded-lg px-4 py-2 disabled:opacity-40 aria-pressed:bg-white aria-pressed:text-primary aria-pressed:shadow-sm dark:aria-pressed:bg-neutral-800"
              aria-pressed={shot === id}
              disabled={id !== 'all' && !available(id + '/all')}
              onclick={() => {
                shot = id;
                focal = 'all';
              }}>{$t(id === 'all' ? 'photoStudy.portraits' : (('gear.shot_' + id) as Translations))}</button
            >
          {/each}
        </div>
        {#if scoped.groups('portraitLayout').every((r) => !r.total)}
          <select
            class="rounded-xl bg-subtle px-3 py-2 text-sm"
            data-testid="portrait-focal"
            aria-label={label('focal')}
            bind:value={focal}
          >
            <option value="all">{$t('photoStudy.anyFocal')}</option>
            {#each bands as id (id)}<option value={id}>{interval(focalField, id)}</option>{/each}
          </select>{/if}
        <span class="text-xs opacity-65">{$t('photoStudy.estimated')}</span>
      </div>
      {#key prefix + model}
        <ThirdChart edges={focalField?.edges} {owner} stats={scoped} {filters} refresh={() => void report.refetch()} />
      {/key}
    {:else}
      {#if tab === 'overview'}<div class="grid grid-cols-2 gap-4 rounded-2xl bg-subtle p-4 md:grid-cols-4">
          {#each [['total', sum.total.toLocaleString(), ''], ['days', stats.days, ''], ['favorites', percentage(sum.favorites, sum.total), sum.favorites + ' / ' + sum.total], ['high', percentage(sum.high, sum.rated), sum.high + ' / ' + sum.rated]] as metric (metric[0])}
            <div>
              <div class="text-sm opacity-70">{$t(('gear.' + metric[0]) as Translations)}</div>
              <strong class="mt-1 inline-block text-2xl tracking-tight tabular-nums md:text-3xl">{metric[1]}</strong>
              <span class="inline-block text-xs opacity-65">{metric[2]}</span>
            </div>
          {/each}
        </div>
      {/if}
      <div class="my-3 flex gap-5 overflow-x-auto text-sm whitespace-nowrap">
        {#each Object.keys(tabs) as key (key)}
          <button
            type="button"
            class="border-b-2 border-transparent pb-2 aria-pressed:border-primary aria-pressed:font-semibold aria-pressed:text-primary"
            aria-pressed={key === tab}
            onclick={() => {
              if (tab === key) return;
              tab = key as keyof typeof tabs;
              mode = tab === 'preference' ? 'overlay' : 'all';
              field =
                tab === 'visual'
                  ? 'thirdLeft'
                  : (tabs[tab].find((key) => stats.groups(key).some((row) => row.bucket !== '__missing')) ??
                    tabs[tab][0]);
            }}>{$t(('gear.' + key) as Translations)}</button
          >
        {/each}
      </div>

      <div class="mb-2 flex flex-wrap gap-1 text-sm">
        {#each tabs[tab] as key (key)}
          <button
            type="button"
            data-testid={'metric-' + key}
            title={key === 'thirdLeft' ? $t('photoStudy.thirdsLine') : label(key)}
            aria-pressed={field === key ||
              (key === 'thirdLeft' && thirdLines.includes(field)) ||
              (key === 'marginLeft' && directions.includes(field))}
            class="rounded-lg px-3 py-2 hover:bg-subtle aria-pressed:bg-subtle aria-pressed:font-semibold aria-pressed:text-primary"
            onclick={() => {
              if (key !== 'thirdLeft' || !thirdLines.includes(field)) field = key;
            }}
            >{key === 'thirdLeft'
              ? $t('photoStudy.thirdsLine')
              : key === 'marginLeft'
                ? $t('photoStudy.margins')
                : short(key)}</button
          >
        {/each}
      </div>
      {#if directions.includes(field)}<div class="mb-3 flex flex-wrap gap-1 text-xs">
          {#each directions as side (side)}<button
              type="button"
              class="rounded-lg px-3 py-2 aria-pressed:bg-primary/10 aria-pressed:text-primary"
              aria-pressed={field === side}
              onclick={() => (field = side)}>{label(side)}</button
            >{/each}
        </div>{/if}
      {#key field + tab + model + year}
        {#if thirdLines.includes(field)}<ThirdChart
            {owner}
            {stats}
            {filters}
            refresh={() => void report.refetch()}
          />{:else}<StudyPanel
            {owner}
            {field}
            {filters}
            {stats}
            bind:mode
            preference={tab === 'preference'}
            label={short(field)}
            format={name}
            definition={fields.data.find((f) => f.id === field)}
            refresh={() => void report.refetch()}
          />{/if}
      {/key}
      {#each changes as change (change.field)}<p class="mt-3 border-l-2 border-primary pl-3 text-sm/6">
          {change.text}
        </p>{/each}
    {/if}
    {#if !portrait}<button
        type="button"
        class="mt-6 py-2 text-sm text-primary"
        data-testid="advanced"
        onclick={() => open()}>{$t('gear.advanced')} →</button
      >
    {/if}
  </section>
{/if}

<style>
  :global(.immich-scrollbar:has([data-study-dashboard])) {
    scrollbar-gutter: stable;
  }
</style>
