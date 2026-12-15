<script lang="ts">
  import type { ResearchFilter } from '#lib/queries/photography.query.ts';
  import { Route } from '#lib/route.ts';
  import { pointModes } from '#lib/utils/portrait-patterns.ts';
  import { t, type Translations } from 'svelte-i18n';
  import ExampleStage from './ExampleStage.svelte';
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
  const groups = $derived(stats.groups('portraitLayout').filter((r) => r.total));
  const lessons = $derived(stats.groups('portraitLesson').filter((r) => r.total));
  let review = $state(false);
  let selected = $state('');
  let joint = $state(false);
  const studying = $derived(review && lessons.length > 0);
  const point = $derived(groups.every((r) => !r.bucket.startsWith('axis')));
  let mode = $state(0);
  const patterns = $derived(stats.groups('portraitPattern').filter((r) => r.total));
  const pattern = $derived(
    point && mode > 0 && !studying && patterns.some((r) => pointModes[mode].keys.includes(r.bucket)),
  );
  const keys = $derived(
    point ? pointModes[pattern ? mode : 0].keys : ['axisLeft', 'axisCenter', 'axisRight', 'axisOther'],
  );
  const count = (key: string) => (pattern ? patterns : groups).find((r) => r.bucket === key)?.total ?? 0;
  const options = $derived(studying ? lessons : (pattern ? patterns : groups).filter((r) => keys.includes(r.bucket)));
  const current = $derived(
    options.find((r) => r.bucket === selected) ?? options.find((r) => !r.bucket.endsWith('Other')) ?? options[0],
  );
  const aligned = $derived(
    !studying && stats.groups('portraitJoint').find((r) => r.bucket === current.bucket + 'On' && r.total),
  );
  const field = $derived(
    studying ? 'portraitLesson' : pattern ? 'portraitPattern' : joint && aligned ? 'portraitJoint' : 'portraitLayout',
  );
  const bucket = $derived(joint && aligned ? aligned.bucket : current.bucket);
  const query = $derived(sampleQuery(field, bucket, filters, true));
  function choose(key: string) {
    selected = key;
    joint = false;
  }
</script>

<div class="grid items-start gap-5 lg:grid-cols-[5fr_7fr]">
  <div class="grid min-w-0 gap-4">
    <div class="flex gap-5 border-b border-subtle">
      {#each [false, true] as mode (mode)}
        {#if !mode || lessons.length}
          <button
            type="button"
            aria-pressed={studying === mode}
            class="min-h-11 border-b-2 border-transparent font-medium aria-pressed:border-primary aria-pressed:text-primary"
            onclick={() => {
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
            class="rounded-xl bg-subtle p-3 text-start text-sm aria-pressed:bg-primary aria-pressed:text-white"
            onclick={() => choose(row.bucket)}
            >{label(row.bucket)} <span class="block text-lg tabular-nums">{row.total}</span></button
          >
        {/each}
      </div>
      <p class="border-s-2 border-amber-400 ps-3 text-sm/6">{label(current.bucket + 'Tip')}</p>
    {:else}
      {#if point}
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
      <div class={'grid gap-2 ' + (point ? 'grid-cols-2' : 'grid-cols-3')}>
        {#each keys as key, i (key)}
          <button
            type="button"
            hidden={pattern && !count(key)}
            disabled={!count(key)}
            data-testid={'layout-' + key}
            aria-pressed={current.bucket === key}
            class="min-h-11 overflow-hidden rounded-xl border border-subtle py-2 text-sm disabled:opacity-40 aria-pressed:border-primary aria-pressed:bg-subtle aria-pressed:text-primary"
            class:col-span-3={!point && i === 3}
            onclick={() => choose(key)}
          >
            {#if !pattern && i < (point ? 4 : 3)}
              {const x = $derived(point ? (i % 2 ? 80 : 40) : 40 + i * 20)}
              <svg class="mx-auto mb-2 w-[90%] rounded-lg bg-[#124747]" viewBox="0 0 120 78" aria-hidden="true">
                <path d="M40 0V78M80 0V78M0 26H120M0 52H120" stroke="#96dcd9" opacity=".65" />
                {#if point}
                  <circle cx={x} cy={i < 2 ? 26 : 52} r="5" fill="#ffda94" />
                {:else}
                  <circle cx={x} cy="24" r="6" fill="#ffda94" />
                  <path d={'M' + x + ' 36v15'} stroke="#ffda94" stroke-width="11" stroke-linecap="round" />
                  <path d={'M' + (x - 3) + ' 50v16m6 0V50'} stroke="#ffda94" stroke-width="4" stroke-linecap="round" />
                {/if}
              </svg>
            {/if}
            {label('layout_' + key)} <span class="font-semibold tabular-nums">{count(key)}</span>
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
        {label(pattern ? (mode === 1 ? 'lineRule' : 'precisionRule') : point ? 'pointRule' : 'axisRule')}
      </p>
    {/if}
    <div class="flex flex-wrap justify-between gap-2 text-sm text-primary">
      <a href={Route.photoSearch(query)} target="_blank" rel="noopener">{$t('photography_research.photos')} →</a>
      {#if !studying}<a href={searchLayout(bucket)} data-testid="portrait-search">{label('searchAll')} ↗</a>{/if}
    </div>
  </div>
  {#key JSON.stringify(query)}<ExampleStage {owner} {refresh} {query} {field} {bucket} />{/key}
</div>
