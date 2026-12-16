<script lang="ts">
  import type { ResearchFilter } from '#lib/queries/photography.query.ts';
  import { t, type Translations } from 'svelte-i18n';
  import { snapshot } from '$app/navigation';

  let {
    facets,
    pending,
    warm,
    lens = $bindable(),
    range = $bindable(),
  }: {
    pending: boolean;
    warm: (range: ResearchFilter) => void;
    facets: Record<string, Record<string, number>>;
    lens: string;
    range: ResearchFilter | undefined;
  } = $props();
  let equivalent = $state(false),
    lo = $state<number>(),
    hi = $state<number>();
  let expanded = $state(false);
  snapshot({
    id: 'portrait-zoom',
    capture: () => ({ expanded, equivalent, lo, hi }),
    restore: (value) => {
      ({ expanded, equivalent, lo, hi } = value);
    },
  });
  const field = $derived(equivalent ? 'eqRange' : 'focalRange');
  const values = $derived(
    Object.entries(facets[field] ?? {})
      .map(([mm, n]) => ({ mm: Number(mm), n }))
      .sort((a, b) => a.mm - b.mm),
  );
  const bands = $derived(
    [0, 24, 35, 70, 135, 300].flatMap((start, i, edges) => {
      const stop = edges[i + 1] ?? Infinity;
      const subset = values.filter((v) => v.mm >= start && v.mm < stop);
      return subset.length > 0
        ? { start, stop, a: subset[0].mm, b: subset.at(-1)!.mm, n: subset.reduce((s, v) => s + v.n, 0) }
        : [];
    }),
  );
  const top = $derived([...values].sort((a, b) => b.n - a.n).slice(0, 5));
  const bins = $derived.by(() => {
    const size = Math.ceil(values.length / 32);
    return Array.from({ length: Math.min(32, Math.ceil(values.length / (size || 1))) }, (_, i) => {
      const part = values.slice(i * size, (i + 1) * size);
      return { a: part[0].mm, b: part.at(-1)!.mm, n: part.reduce((n, v) => n + v.n, 0) };
    });
  });
  const max = $derived(Math.max(1, ...bins.map((b) => b.n)));
  const label = (k: string) => $t(('photoStudy.' + k) as Translations);
  function prepare() {
    const a = lo ?? values[0]?.mm,
      b = hi ?? values.at(-1)?.mm;
    if (b !== undefined && a > 0 && a <= b && b <= 100_000) warm({ field, bucket: a + ':' + b });
  }
  function apply(a?: number, b?: number) {
    lo = a;
    hi = b;
    range = a && b ? { field, bucket: a + ':' + b } : undefined;
  }
</script>

<details bind:open={expanded} class="mb-3 rounded-xl border border-subtle text-sm">
  <summary class="cursor-pointer truncate px-4 py-3 font-medium text-primary"
    >{lens || label('allLenses')} · {range
      ? (equivalent ? '≈ ' : '') + range.bucket.replace(':', ' – ') + ' mm'
      : label('zoom')}</summary
  >
  <div class="grid grid-cols-1 gap-3 px-4 pb-4">
    <div class="flex flex-wrap gap-2">
      <select
        class="max-w-full truncate rounded-lg bg-subtle p-2"
        aria-label={label('allLenses')}
        bind:value={lens}
        onchange={() => apply()}
        ><option value="">{label('allLenses')}</option>
        {#each Object.entries(facets.portraitLens ?? {}) as [key, n] (key)}<option value={key}>{key} · {n}</option
          >{/each}</select
      >
      <button
        type="button"
        class="rounded-lg bg-subtle px-3 py-2"
        onclick={() => {
          equivalent = !equivalent;
          apply();
        }}>{label(equivalent ? 'equivalent' : 'actual')} ⇄</button
      >
      {#if equivalent}<span class="self-center text-xs">{label('cropHint')}</span>{/if}
    </div>
    {#if values.length}
      <div class="flex h-12 items-end gap-0.5">
        {#each bins as b (b.a)}
          <button
            type="button"
            class="min-h-1 flex-1 rounded-t bg-indigo-400 hover:bg-indigo-600"
            style:height={(100 * b.n) / max + '%'}
            title={b.a + ' – ' + b.b + ' mm · ' + b.n}
            aria-label={b.a + ' – ' + b.b + ' mm · ' + b.n}
            onclick={() => apply(b.a, b.b)}
          ></button>
        {/each}
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <select
          data-testid="portrait-focal"
          aria-label={label('anyFocal')}
          class="rounded-lg bg-subtle p-2"
          value={bands.find((b) => b.a === lo && b.b === hi)?.start ?? 'all'}
          onchange={(e) => {
            const start = Number(e.currentTarget.value);
            const band = bands.find((b) => b.start === start);
            apply(band?.a, band?.b);
          }}
        >
          <option value="all">{label('anyFocal')}</option>
          {#each bands as band (band.start)}<option value={band.start}
              >{band.start === 0
                ? '< ' + band.stop
                : band.stop === Infinity
                  ? '≥ ' + band.start
                  : band.start + ' – <' + band.stop} mm · {band.n}</option
            >{/each}</select
        >
        <select
          class="rounded-lg bg-subtle p-2"
          aria-label={label('exact')}
          value={lo === hi ? lo : undefined}
          onchange={(e) => {
            const n = Number(e.currentTarget.value);
            apply(n || undefined, n || undefined);
          }}
          ><option value="">{label('exact')}</option>{#each values as v (v.mm)}<option value={v.mm}
              >{v.mm} mm · {v.n}</option
            >{/each}</select
        >
        {#each top as v (v.mm)}<button
            class="rounded-md bg-subtle p-2 text-xs"
            type="button"
            onclick={() => apply(v.mm, v.mm)}>{v.mm} mm · {v.n}</button
          >{/each}
      </div>
      <div class="flex flex-wrap items-center gap-2">
        {#each [false, true] as end (end)}
          {const name = $derived(label(end ? 'maxZoom' : 'minZoom'))}
          <input
            type="range"
            class="min-w-20 flex-1"
            aria-label={name}
            min={values[0].mm}
            max={values.at(-1)?.mm}
            step="any"
            value={(end ? hi : lo) ?? (end ? values.at(-1)?.mm : values[0].mm)}
            oninput={(e) => {
              const n = Number(Number(e.currentTarget.value).toFixed(2));
              if (end) hi = n;
              else lo = n;
            }}
          />
          <input
            type="number"
            class="w-20 rounded-lg bg-subtle p-2"
            aria-label={name}
            min="0"
            step="any"
            value={end ? hi : lo}
            placeholder={String(end ? values.at(-1)?.mm : values[0].mm)}
            oninput={(e) => {
              const n = e.currentTarget.valueAsNumber || undefined;
              if (end) hi = n;
              else lo = n;
            }}
          />
        {/each}mm
        <button
          type="button"
          class="rounded-lg bg-primary px-3 py-2 text-white disabled:opacity-50"
          onpointerenter={prepare}
          onfocus={prepare}
          disabled={(lo ?? values[0].mm) <= 0 ||
            (lo ?? values[0].mm) > (hi ?? values.at(-1)!.mm) ||
            (hi ?? 0) > 100_000}
          onclick={() => apply(lo ?? values[0].mm, hi ?? values.at(-1)?.mm)}>{label('applyZoom')}</button
        >
        <button type="button" class="p-2 text-primary" onclick={() => apply()}>{label('anyFocal')}</button>
      </div>
    {:else}<span>{$t(pending ? 'loading' : 'nothing_here_yet')}</span>{/if}
  </div>
</details>
