<script lang="ts">
  import { getSearchPresetQuery } from '#lib/managers/search-manager.svelte.ts';
  import type { ResearchFilter } from '#lib/queries/photography.query.ts';
  import { Route } from '#lib/route.ts';
  import type { SearchExifCondition } from '#lib/types.ts';
  import { t, type Translations } from 'svelte-i18n';
  import ExampleStage from './ExampleStage.svelte';
  import PortraitBoard from './PortraitBoard.svelte';
  import ThirdMap from './ThirdMap.svelte';
  import { percentage } from './gear.ts';
  import { cohorts, difference, frame, type Cohort, type Pick } from './thirds.ts';
  import { sampleQuery, type Stats } from './visual.ts';

  let {
    edges = [],
    owner,
    stats,
    filters,

    refresh,
  }: {
    edges?: number[];
    owner: string;
    stats: Stats;
    filters: ResearchFilter[];

    refresh: () => void;
  } = $props();
  function searchLayout(bucket: string, lens?: string, range?: ResearchFilter) {
    const shot = filters.find((f) => f.field === 'shot')?.bucket;
    const band = Number(filters.find((f) => f.field === 'focal')?.bucket);
    const exifConditions: SearchExifCondition[] = [];
    if (range?.field === 'focalRange') {
      const [lo, hi] = range.bucket.split(':').map(Number);
      if (lo === hi) exifConditions.push({ field: 'focalLength', operator: 'eq', value: lo });
      else
        exifConditions.push(
          { field: 'focalLength', operator: 'gte', value: lo },
          { field: 'focalLength', operator: 'lte', value: hi },
        );
    } else if (edges[band] !== undefined) {
      exifConditions.push({ field: 'focalLength', operator: edges[band] === 0 ? 'gt' : 'gte', value: edges[band] });
      if (edges[band + 1] !== undefined)
        exifConditions.push({ field: 'focalLength', operator: 'lt', value: edges[band + 1] });
    }
    return Route.search(
      getSearchPresetQuery({
        lensModel: lens || undefined,
        forkPlacement: [bucket],
        forkShot: shot ? [shot] : undefined,
        exifConditions,
      }),
    );
  }
  const frames = $derived(cohorts.map((m) => frame(stats, m)));
  const all = $derived(frames[0]);
  let expanded = $state(false);
  let selected = $state<Pick & { n: number }>();
  let compare = $state(false);
  let target = $state<Cohort>('favorites');
  const choice = $derived(selected ?? all.primary);
  const line = $derived(all.lines.find((l) => l.field === choice.field) ?? all.lines[0]);
  const other = $derived(frames.find((f) => f.metric === target) ?? frames[1]);
  const delta = $derived(difference(all, other));
  const position = (key: string) => $t(('photoStudy.layout_' + key) as Translations);
  const name = (key: string) => $t(('photoStudy.third_' + key) as Translations);
  const label = (key: string) => $t(('photography_research.fields.' + key) as Translations);
  const title = (m: Cohort) =>
    $t(m === 'high' ? 'photoStudy.stars' : m === 'total' ? 'photoStudy.all' : 'photoStudy.favorites');
  const room = $derived(stats.groups(choice.field + 'Space').filter((r) => r.bucket.startsWith(choice.bucket + ':')));
  const side = $derived(room[0]?.bucket.split(':', 2)[1]);
  const count = $derived(choice.n);
  const missing = $derived(stats.sum.total - all.total);
  let rightPick = $state<Pick>();
  const right = $derived(rightPick ?? delta ?? other.primary);
  let leftPick = $state<Pick>();
  const left = $derived(compare ? (leftPick ?? all.primary) : choice);
  function choose(p: Pick & { n: number }) {
    selected = p;
    compare = false;
  }
</script>

{#if stats.groups('portraitLayout').some((r) => r.total)}
  <PortraitBoard {owner} {stats} {filters} {refresh} {searchLayout} />
{:else if all.total}
  <div class="mb-4 flex flex-wrap items-center gap-2">
    {#each [false, true] as value (value)}
      <button
        type="button"
        class="rounded-full px-4 py-2 text-sm aria-pressed:bg-primary aria-pressed:text-white"
        aria-pressed={compare === value}
        onclick={() => {
          compare = value;
          if (value && !other.total && frames[2].total) target = 'high';
        }}>{value ? $t('photoStudy.taste') : $t('photoStudy.habit')}</button
      >
    {/each}
    {#if compare}
      <div class="ml-auto flex gap-2">
        {#each frames.slice(1) as item (item.metric)}
          <button
            type="button"
            class="rounded-lg px-3 py-2 text-xs aria-pressed:bg-subtle aria-pressed:text-primary"
            aria-pressed={target === item.metric}
            onclick={() => {
              target = item.metric;
              rightPick = undefined;
            }}>{title(item.metric)}</button
          >
        {/each}
      </div>
    {/if}
  </div>
  {#if compare}
    {#if other.total}
      <p class="mb-4 text-sm" data-testid="third-insight">
        {#if delta}{$t(delta.delta > 0 ? 'photoStudy.more' : 'photoStudy.less', {
            values: {
              group: title(target),
              corner: position(delta.bucket),
              points: (Math.abs(delta.delta) * 100).toFixed(1),
            },
          })}{:else}{$t(other.total < 20 ? 'gear.small' : 'photoStudy.noGap')}{/if}
      </p>
      <div class="mb-4 grid gap-4 sm:grid-cols-2">
        {#each [all, other] as data, i (data.metric)}
          <div class="flex items-center gap-4">
            <div class="w-1/2 max-w-56">
              <ThirdMap
                {data}
                scale={Math.max(all.best.share, other.best.share)}
                selected={i ? right : left}
                pick={(p) => {
                  if (i) rightPick = p;
                  else leftPick = p;
                }}
              />
            </div>
            <div>
              <p class="text-xs opacity-65">{title(data.metric)} · {data.total}</p>
              <p class="mt-1 font-medium">{position((i ? right : left).bucket)}</p>
            </div>
          </div>
        {/each}
      </div>
    {:else}<p class="py-10 text-sm">{$t('gear.noMetric')}</p>{/if}
  {/if}
  <div class:split={!compare} class="grid gap-6">
    {#if !compare}
      <div data-testid="distribution" class="habit" data-field={choice.field}>
        <div class="mb-2 flex flex-wrap items-baseline justify-between gap-2">
          <h3 class="font-semibold">
            {all.best.n > all.transition.n && all.cells.filter((d) => d.n === all.best.n).length === 1
              ? $t('photoStudy.frequent', { values: { corner: position(all.best.bucket) } })
              : $t('photoStudy.habit')}
          </h3>
          <span class="text-xs opacity-70">{$t('photoStudy.photosCount', { values: { count: all.total } })}</span>
        </div>
        <ThirdMap
          data={all}
          selected={choice}
          pick={(v) => {
            expanded = false;
            choose(all.cells.find((c) => c.bucket === v.bucket) ?? all.primary);
          }}
        />
        <p class="my-2 text-xs opacity-70">{$t('photoStudy.mapHint')}</p>

        <div class="flex flex-wrap items-center gap-3 text-xs">
          {#if all.transition.n}<button
              type="button"
              data-testid="place-transition"
              class="rounded-lg bg-subtle px-3 py-2 aria-pressed:text-primary"
              aria-pressed={choice.bucket === 'transition'}
              onclick={() => {
                expanded = false;
                choose(all.transition);
              }}>{position('transition')} · {all.transition.n}</button
            >{/if}
          <button
            type="button"
            class="py-2 text-primary"
            aria-expanded={expanded}
            onclick={() => {
              expanded = !expanded;
              if (!expanded) selected = undefined;
            }}>{$t('photoStudy.precise')} {expanded ? '−' : '+'}</button
          >
        </div>
        {#if expanded}<p class="my-2 text-xs opacity-70">{$t('photoStudy.contactOnly')}</p>
          <div class="flex flex-wrap gap-1" data-testid="third-lines">
            {#each all.lines as l (l.field)}
              <button
                type="button"
                class="rounded-lg px-3 py-2 text-xs aria-pressed:bg-primary/10 aria-pressed:font-semibold aria-pressed:text-primary"
                aria-pressed={l.field === choice.field}
                onclick={() => choose([...l.buckets].sort((a, b) => b.n - a.n)[0])}>{label(l.field)}</button
              >
            {/each}
          </div>
          <div class="mt-2 flex flex-wrap gap-1">
            {#each line.buckets as b (b.bucket)}
              <button
                type="button"
                disabled={!b.n}
                class="rounded-md border border-current/10 p-2 text-xs disabled:opacity-35 aria-pressed:border-primary aria-pressed:text-primary"
                title={b.n + ' / ' + line.total + ' · ' + percentage(b.n, line.total)}
                aria-pressed={choice.bucket === b.bucket}
                onclick={() => choose(b)}>{name(b.bucket)}</button
              >
            {/each}
          </div>
        {/if}
        <div class="mt-3 flex flex-wrap items-center gap-2 text-sm" data-testid="third-space">
          <span
            >{choice.field === 'placement'
              ? position(choice.bucket)
              : label(choice.field) + ' · ' + name(choice.bucket)} · {$t('photoStudy.photosCount', {
              values: { count },
            })}</span
          >
          {#if side && room[0].total > count / 2}<span class="text-primary"
              >{side === 'balanced'
                ? $t('photoStudy.balance')
                : $t('photoStudy.greater', { values: { side: label(side) } })}
              {percentage(room[0].total, count)}</span
            >{/if}
          <a
            class="ml-auto py-1 text-primary"
            data-testid="report-group"
            href={Route.photoSearch(sampleQuery(choice.field, choice.bucket, filters, true))}
            target="_blank"
            rel="noopener">{$t('photoStudy.searchGroup')} ↗</a
          >
          {#if choice.field === 'placement'}<a
              class="py-1 text-primary"
              data-testid="portrait-search"
              target="_blank"
              rel="noopener"
              href={searchLayout(choice.bucket)}>{$t('photoStudy.searchAll')} ↗</a
            >{/if}
        </div>
      </div>
    {/if}
    {#if !compare}
      {const query = $derived(sampleQuery(choice.field, choice.bucket, filters, true))}
      {#key JSON.stringify(query)}<ExampleStage
          {owner}
          {refresh}
          {query}
          field={choice.field}
          bucket={choice.bucket}
        />{/key}
    {/if}
  </div>
  {#if missing > 0}<p class="mt-4 text-xs opacity-60">
      {$t('photoStudy.coverMissing', { values: { count: missing } })}
    </p>{/if}
  <details class="mt-3 text-xs/6 opacity-70">
    <summary class="cursor-pointer">{$t('photography_research.method')}</summary>{$t('photoStudy.layoutRule')}
    {$t('photoStudy.mapRule')}
  </details>
{:else}<p class="py-10">{$t('gear.noMetric')}</p>{/if}

<style>
  @media (min-width: 1000px) {
    .split {
      grid-template-columns: minmax(0, 5fr) minmax(0, 7fr);
    }
  }
</style>
