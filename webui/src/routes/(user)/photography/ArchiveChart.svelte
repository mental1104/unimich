<script lang="ts">
  import {
    bucketLabel,
    type ResearchField,
    type ResearchFilter,
    type ResearchResult,
  } from '#lib/queries/photography.query.ts';
  import { t, type Translations } from 'svelte-i18n';
  import { SvelteMap } from 'svelte/reactivity';
  import { thirdLines } from './visual.ts';

  let {
    data,
    other,
    xf,
    yf,
    selection,
    select,
  }: {
    data: ResearchResult;
    other?: ResearchResult;
    xf: ResearchField;
    yf?: ResearchField;
    selection: ResearchFilter[];
    select: (a: string, b: string) => void;
  } = $props();
  const missing = '__missing';
  const label = (f: ResearchField) => $t(('photography_research.fields.' + f.id) as Translations);
  function bucket(f: ResearchField, v: string) {
    if ((f.id === 'light' || f.id === 'role') && v !== missing) return $t(('photography.' + v) as Translations);
    if (f.id === 'placement' && v !== missing) return $t(('photoStudy.layout_' + v) as Translations);
    if (thirdLines.includes(f.id) && v !== missing) return $t(('photoStudy.third_' + v) as Translations);
    if (f.id === 'outlineLine' || f.id === 'outlineCross') {
      if (v === '0') return $t(f.id === 'outlineLine' ? 'photoStudy.touches' : 'photoStudy.covers');
      if (v === '1') return $t('photoStudy.near');
    } else if (f.id === 'favorite' && v !== missing)
      return $t(v === 'yes' ? 'photography_research.liked' : 'photography_research.unliked');
    return bucketLabel(f, v, $t('photography_research.missing'));
  }
  const valid = $derived(data.cells.filter((c) => c.x !== missing && c.y !== missing));
  const unavailable = $derived(data.cells.filter((c) => c.x === missing || c.y === missing));
  function axis(field: ResearchField, values: string[]) {
    return field.edges
      ? field.edges.map((_, i) => String(i))
      : [...new Set(values)].sort((a, b) => a.localeCompare(b, undefined, { numeric: true }));
  }
  const cols = $derived(
    axis(
      xf,
      valid.map((c) => c.x),
    ),
  );
  const rows = $derived(
    yf
      ? axis(
          yf,
          valid.map((c) => c.y),
        )
      : [],
  );
  const matrix = $derived(yf && valid.length > 0 && cols.length * rows.length <= 500);
  const aCounts = $derived(new Map(data.cells.map((c) => [c.x, c.count])));
  const bCounts = $derived(new Map(other?.cells.map((c) => [c.x, c.count])));
  const bars = $derived(
    [...new Set([...aCounts.keys(), ...bCounts.keys()])].sort(
      (a, b) =>
        Number(a === missing) - Number(b === missing) ||
        (xf.edges || xf.id === 'year' ? Number(a) - Number(b) : (aCounts.get(b) ?? 0) - (aCounts.get(a) ?? 0)),
    ),
  );
  const heat = $derived(new Map(valid.map((c) => [JSON.stringify([c.x, c.y]), c.count])));
  const peak = $derived(Math.max(1, ...valid.map((c) => c.count)));
  const share = (count: number, total: number) => (total ? (count / total) * 100 : 0);
  const active = (a: string, b = '') => selection[0]?.bucket === a && (selection[1]?.bucket ?? '') === b;
  let scale = $state('count');
  const totals = $derived.by(() => {
    const byX = new SvelteMap<string, number>(),
      byY = new SvelteMap<string, number>();
    for (const c of valid) {
      byX.set(c.x, (byX.get(c.x) ?? 0) + c.count);
      byY.set(c.y, (byY.get(c.y) ?? 0) + c.count);
    }
    return { byX, byY };
  });
  function intensity(a: string, b: string, n: number) {
    return n / (scale === 'count' ? peak : (scale === 'row' ? totals.byY.get(b) : totals.byX.get(a)) || 1);
  }
</script>

<div data-testid="research-distribution" class="min-w-0 text-sm tabular-nums">
  {#if yf}
    <div class="mb-4 flex flex-wrap items-center justify-between gap-2">
      <strong>{label(yf)} ↓ · {label(xf)} →</strong>
      {#if matrix}<select
          class="rounded-md bg-subtle p-2"
          aria-label={$t('photography_research.scale')}
          bind:value={scale}
        >
          {#each ['count', 'row', 'column'] as key (key)}<option value={key}
              >{$t(('photography_research.' + key) as Translations)}</option
            >{/each}</select
        >{/if}
    </div>
    {#if matrix}
      <div class="max-h-128 overflow-auto">
        <table class="w-full border-separate border-spacing-1 text-center text-xs">
          <thead
            ><tr
              ><th></th>{#each cols as a (a)}<th scope="col" class="min-w-16 pb-2 font-normal">{bucket(xf, a)}</th
                >{/each}</tr
            ></thead
          >
          <tbody
            >{#each rows as b (b)}<tr
                ><th scope="row" class="min-w-20 text-start font-normal">{bucket(yf, b)}</th>
                {#each cols as a (a)}
                  {const n = $derived(heat.get(JSON.stringify([a, b])) ?? 0)}
                  {const strength = $derived(Math.sqrt(intensity(a, b, n)))}
                  <td
                    ><button
                      type="button"
                      disabled={n === 0}
                      data-testid={n ? 'research-cell' : undefined}
                      aria-pressed={active(a, b)}
                      title={bucket(xf, a) + ' × ' + bucket(yf, b) + ' · ' + n}
                      class="h-10 w-full rounded-sm bg-subtle hover:outline-2 disabled:pointer-events-none aria-pressed:outline-2 aria-pressed:outline-orange-500"
                      style:background-color={n
                        ? 'color-mix(in srgb,#224cac ' + (12 + 88 * strength) + '%,#eef4ff)'
                        : undefined}
                      style:color={n ? (strength > 0.54 ? 'white' : '#10254e') : undefined}
                      onclick={() => select(a, b)}
                      >{n
                        ? scale === 'count'
                          ? n.toLocaleString()
                          : (100 * strength * strength).toFixed(1) + '%'
                        : '·'}</button
                    ></td
                  >
                {/each}</tr
              >{/each}</tbody
          >
        </table>
      </div>
    {/if}
    <div class="mt-2 max-h-72 overflow-auto">
      {#each matrix ? unavailable : data.cells as c (JSON.stringify([c.x, c.y]))}
        <button
          type="button"
          data-testid="research-cell"
          aria-pressed={active(c.x, c.y)}
          class="flex w-full justify-between gap-3 rounded-md p-2 text-start text-xs hover:bg-subtle aria-pressed:text-primary"
          onclick={() => select(c.x, c.y)}
          ><span>{bucket(xf, c.x)} × {bucket(yf, c.y)}</span><strong>{c.count.toLocaleString()}</strong></button
        >
      {/each}
    </div>
  {:else}
    <div class="max-h-124 overflow-y-auto pe-2">
      {#each bars as a (a)}
        <button
          type="button"
          data-testid="research-cell"
          class="grid w-full gap-2 rounded-lg px-3 py-2.5 text-start hover:bg-subtle aria-pressed:bg-immich-primary/10 aria-pressed:text-primary"
          aria-pressed={active(a)}
          onclick={() => select(a, '')}
        >
          <span class="flex justify-between gap-2"
            ><span>{bucket(xf, a)}</span>{#if !other}<strong
                >{(aCounts.get(a) ?? 0).toLocaleString()}
                <span class="ms-2 text-xs font-normal">{share(aCounts.get(a) ?? 0, data.total).toFixed(1)}%</span
                ></strong
              >{/if}</span
          >
          {#each other ? [data, other] : [data] as set, i (i)}
            {const count = $derived((i ? bCounts : aCounts).get(a) ?? 0)}
            <span class="flex items-center gap-2 text-xs">
              {#if other}<span>{i ? 'B' : 'A'}</span>{/if}
              <span class="h-2 flex-1 overflow-hidden rounded-full bg-current/5"
                ><span
                  class="block h-full rounded-full motion-safe:transition-all {i
                    ? 'bg-orange-500'
                    : 'bg-immich-primary dark:bg-immich-dark-primary'}"
                  style:width={share(count, set.total) + '%'}
                ></span></span
              >
              {#if other}<span class="min-w-24 text-end"
                  >{count.toLocaleString()} · {set.total ? share(count, set.total).toFixed(1) + '%' : '—'}</span
                >{/if}
            </span>
          {/each}
        </button>
      {/each}
    </div>
  {/if}
</div>
